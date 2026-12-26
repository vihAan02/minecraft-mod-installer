package install

import (
	"context"
	"errors"
	"io/fs"
)

// Problem is a failure worded for the person at the window.
type Problem struct {
	Title  string
	Advice string
	Err    error
}

func (p *Problem) Error() string {
	if p.Err != nil {
		return p.Title + ": " + p.Err.Error()
	}
	return p.Title
}

func (p *Problem) Unwrap() error { return p.Err }

func problem(err error, title, advice string) error { return &Problem{title, advice, err} }

// explain turns an error into a Problem that says what to do about it.
func explain(err error) error {
	var known *Problem
	var status statusError
	var connection connectionError
	switch {
	case err == nil, errors.As(err, &known), errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, errWrongFile):
		return problem(err, "A mod didn't download correctly",
			"What arrived isn't the file the pack expects, so it wasn't used. Press Try again. If it keeps happening, tell whoever sent you this installer.")
	case errors.As(err, &status) && (status.code == 404 || status.code == 410):
		return problem(err, "A mod is no longer available",
			"Its author may have taken it down. Tell whoever sent you this installer, so they can send an updated one.")
	case errors.As(err, &status), errors.As(err, &connection):
		return problem(err, "Couldn't reach the mod downloads",
			"Check your internet connection, then press Try again.")
	case isFileInUse(err):
		return problem(err, "Minecraft is still running",
			"One of its files is in use. Close the game, then press Try again.")
	case isDiskFull(err):
		return problem(err, "There isn't enough disk space",
			"Free up some space, then press Try again.")
	case errors.Is(err, fs.ErrPermission):
		return problem(err, "Minecraft's folder can't be changed",
			"Close Minecraft if it's running, then press Try again. If that doesn't help, sign in to this computer with the account you normally play on.")
	}
	return problem(err, "Something went wrong", "Press Try again. If it keeps happening, send a picture of this window to whoever sent you the installer.")
}
