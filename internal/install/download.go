package install

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"modpackinstaller/pack"
)

const (
	userAgent  = "fabric-modpack-installer/1.0"
	atOnce     = 4
	tries      = 3
	stallAfter = 30 * time.Second
)

var retryPause = 2 * time.Second

var errWrongFile = errors.New("the download doesn't match its checksum")

type statusError struct{ code int }

func (e statusError) Error() string { return fmt.Sprintf("the server answered %d", e.code) }

// NewClient returns the web client downloads use. It never follows a redirect
// to an unencrypted address.
func NewClient() *http.Client {
	return &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("redirected to an unencrypted address")
		}
		return nil
	}}
}

// downloadAll fetches every file into dir and checks each one. It returns
// where each file landed, by its path in the pack.
func downloadAll(ctx context.Context, client *http.Client, files []pack.File, dir string, report func(string, int64, int64)) (map[string]string, error) {
	staged := map[string]string{}
	if len(files) == 0 {
		return staged, nil
	}
	if client == nil {
		client = NewClient()
	}
	var total, done, finished int64
	for i, f := range files {
		total += f.FileSize
		staged[f.Path] = filepath.Join(dir, fmt.Sprintf("%d.part", i))
	}
	tell := func() {
		n := atomic.LoadInt64(&finished)
		if n >= int64(len(files)) {
			n = int64(len(files)) - 1
		}
		report(fmt.Sprintf("Downloading mod %d of %d", n+1, len(files)), atomic.LoadInt64(&done), total)
	}
	tell()

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	queue := make(chan pack.File)
	var wg sync.WaitGroup
	for range min(atOnce, len(files)) {
		wg.Go(func() {
			for f := range queue {
				err := downloadOne(ctx, client, f, staged[f.Path], func(n int64) {
					atomic.AddInt64(&done, n)
					tell()
				})
				if err != nil {
					cancel(fmt.Errorf("%s: %w", path.Base(f.Path), err))
					return
				}
				atomic.AddInt64(&finished, 1)
				tell()
			}
		})
	}
feed:
	for _, f := range files {
		select {
		case queue <- f:
		case <-ctx.Done():
			break feed
		}
	}
	close(queue)
	wg.Wait()
	return staged, context.Cause(ctx)
}

func downloadOne(ctx context.Context, client *http.Client, f pack.File, to string, add func(int64)) error {
	var err error
	for try := range tries {
		if try > 0 {
			select {
			case <-time.After(retryPause * time.Duration(try)):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		var got int64
		err = fetch(ctx, client, f.Downloads[try%len(f.Downloads)], f, to, func(n int64) { got += n; add(n) })
		if err == nil {
			return nil
		}
		add(-got)
		if ctx.Err() != nil {
			return err
		}
	}
	return err
}

func fetch(ctx context.Context, client *http.Client, from string, f pack.File, to string, add func(int64)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := time.AfterFunc(stallAfter, func() { cancel(os.ErrDeadlineExceeded) })
	defer stalled.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return networkError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError{resp.StatusCode}
	}

	out, err := os.Create(to)
	if err != nil {
		return err
	}
	sum := sha512.New()
	buf := make([]byte, 64<<10)
	var size int64
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			stalled.Reset(stallAfter)
			size += int64(n)
			if size > f.FileSize {
				err = errWrongFile
				break
			}
			sum.Write(buf[:n])
			if _, err = out.Write(buf[:n]); err != nil {
				break
			}
			add(int64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			err = networkError(ctx, rerr)
			break
		}
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if size != f.FileSize || hex.EncodeToString(sum.Sum(nil)) != f.Hashes.SHA512 {
		return errWrongFile
	}
	return nil
}

// networkError marks a failure as a connection problem, whatever lies below.
func networkError(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		err = cause
	}
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	return connectionError{err}
}

type connectionError struct{ error }

func (e connectionError) Unwrap() error { return e.error }

func hashBytes(b []byte) string {
	sum := sha512.Sum512(b)
	return hex.EncodeToString(sum[:])
}

func hashFile(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha512.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func hashMatches(name, want string) bool {
	got, err := hashFile(name)
	return err == nil && got == want
}
