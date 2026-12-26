# w27-smp installer

One file that installs a ready-to-play Minecraft version called **w27-smp**, with Fabric and all the mods already in it. Press Play and you're in the world.

**Don't send friends here.** They get a small download page, and never have to see GitHub. The page isn't online yet (December 25, 2026), and neither is the first installer. [For the owner](#the-friends-page) says how it works.

## For players

| Windows 10 or 11 | Mac (macOS 13 or newer) |
| --- | --- |
| [**Download for Windows**](https://github.com/vihAan02/minecraft-mod-installer/releases/latest/download/w27-smp-installer.exe) | [**Download for Mac**](https://github.com/vihAan02/minecraft-mod-installer/releases/latest/download/w27-smp-installer.dmg) |

You need Minecraft: Java Edition and its normal launcher from minecraft.net or the Microsoft Store, opened at least once. You don't need Java or Fabric.

1. Quit the Minecraft Launcher, then open the installer and press **Install**.
2. Press **Open the Minecraft Launcher**, then **Play**. The first start takes a few minutes, because the launcher downloads Minecraft itself.
3. The game opens straight in the world. You have to be on the server's whitelist first, so send the owner your Minecraft name.

**Keep the installer.** When there's an update, the server tells you in the chat. Quit Minecraft and the launcher, open the same installer and press **Update**. It keeps your worlds, your settings and any mods you added yourself. If something breaks, the same button says **Repair**.

### The warning on first open

Neither file is signed, so both systems warn. That happens once: updates arrive through the installer you already have, so there is no new file to warn about.

**Windows**

1. The browser may say the file isn't commonly downloaded. Choose **Keep**.
2. A blue box says "Windows protected your PC". Press **More info**, then **Run anyway**.

On a Windows 11 PC with Smart App Control turned on, there is no Run anyway. Windows blocks the file, and the only ways past it are signing the installer or turning Smart App Control off for the whole PC.

**Mac**

1. Open the `.dmg`, then double-click **Install w27-smp**. macOS says Apple could not verify it. Press **Done**, not Move to Trash.
2. Open **System Settings > Privacy & Security**, scroll down, and press **Open Anyway**. The button stays for about an hour after the first try.
3. Confirm, and enter the Mac's password or use Touch ID.

The old trick of right-clicking and choosing Open no longer works.

## For the owner: changing the pack

**The usual way** is the Mods page on the dashboard. Search for mods or upload them there, and it sorts them: what the server runs goes to the server, and what only players run goes on this list alone. Press **Install** and the new list lands in this repository. Every mod for players has to be on [Modrinth](https://modrinth.com), because that's where their installers download it.

**By hand** works only until the dashboard is connected to this repository: edit `pack/modrinth.index.json` here and commit. After that the server's list counts, and the next **Install** would undo what was changed here.

Either way, GitHub notices the change, checks the list, builds both installers and publishes them as the next version. That takes about three minutes, and [Actions](https://github.com/vihAan02/minecraft-mod-installer/actions) shows how far it is. If the list has a mistake in it, nothing is published and everyone keeps the version they have. A mod that only the server runs changes nothing for friends, so it makes no new version.

### How an update reaches everyone

1. Each release holds `w27-smp.mrpack`, the whole pack in one small file. The mods themselves are only linked.
2. Every installer looks for the newest one when it opens, so a copy that was downloaded months ago still installs today's pack. Without internet it uses the last one it saw.
3. The pack brings a tiny mod with one line of text in it, under a name that changes with each version. When someone joins, the server asks for the newest version's line. Whoever doesn't have it sees "your modpack is out of date" instead. There is no code in that mod.

### The friends' page

`site/` is one plain page with a button for Windows and one for Mac. It is online at https://w27-smp-mods.vercel.app, as a Vercel project with `site` as its root folder. Every push here updates it. Its short addresses lead to the newest release here:

| Address | Leads to |
| --- | --- |
| `/windows` and `/mac` | the installers |
| `/w27-smp.mrpack` | the pack that installers update from |
| `/latest.json` | the newest version number, for the server's chat message |

Its address is `w27-smp-mods.vercel.app`, and `pack/installer.json` has it twice: as `home`, and with `/w27-smp.mrpack` after it as `updates`. Put the page online **before the first installer is built**. An installer always looks at the address that was in it when it was built, so nobody else may own it, and it has to keep working. If Vercel gives the project another address, change both lines first.

The page and the installer windows look like the dashboard. All three use the font Geist, whose licence (SIL Open Font License) is beside each copy. `cmd/installer/fonts` has three fixed weights as well, because Windows' own controls can't use a font file for web pages. They were made from the same Geist 1.800, and the boldest is spaced a little closer, as on the dashboard.

### The mod list

One file decides everything: `pack/modrinth.index.json`. It is Modrinth's own modpack format, the same file found inside every `.mrpack`.

```json
{
  "formatVersion": 1,
  "game": "minecraft",
  "versionId": "auto",
  "name": "w27-smp",
  "dependencies": {
    "minecraft": "26.4.1",
    "fabric-loader": "0.20.1"
  },
  "files": [
    {
      "path": "mods/sodium-fabric-0.9.4+mc26.4.jar",
      "hashes": { "sha1": "db5d21e7...", "sha512": "e4dea884..." },
      "env": { "client": "required", "server": "unsupported" },
      "downloads": ["https://cdn.modrinth.com/data/AANobbMI/versions/Q5eO2uNw/sodium-fabric-0.9.4%2Bmc26.4.jar"],
      "fileSize": 2228088
    }
  ]
}
```

| Field | What to write |
| --- | --- |
| `versionId` | `"auto"`. The build then numbers each new list 1, 2, 3 and so on. A fixed value also works, but the build refuses to reuse one for a different list. |
| `name` | What friends see in the window and in the Minecraft Launcher. |
| `dependencies` | Both are needed. The build fetches the matching Fabric profile itself. Any other loader is refused. |
| `files[].path` | `mods/` plus Modrinth's `filename`. |
| `files[].hashes` | `sha512` is required and is checked on every download. `sha1` keeps the file valid for other launchers. |
| `files[].env.client` | `"unsupported"` for a mod only the server runs, which leaves it out for players. Otherwise `"required"`. |
| `files[].env.server` | `"unsupported"` for a mod only players run. The installer ignores this one. The server side can use it. |
| `files[].downloads` | Modrinth's `url`, exactly as given. Only `cdn.modrinth.com`, `github.com`, `raw.githubusercontent.com` and `gitlab.com` over https are accepted. |
| `files[].fileSize` | Modrinth's `size`, in bytes. |

All of these come straight from `GET https://api.modrinth.com/v2/project/{slug}/version?loaders=["fabric"]&game_versions=["26.4.1"]`: take the version you want, then the entry in `files` with `"primary": true`. For `env`, a version whose `environment` is `client_only` gets `server: "unsupported"`. When you aren't sure, write `"required"` for both. Add every entry in `dependencies` marked `required` as a mod too.

Write the file to a temporary name and rename it into place, so a build never reads half a file.

### Building by hand

```
sh build.sh
```

That reads `pack/` and writes to `dist/`. To use other folders:

```
sh build.sh -pack /srv/minecraft/pack -out /srv/minecraft/installers
```

It needs no answers and no accounts, so a dashboard or a script can run it. It prints what it did, and it exits with 0 when it built something or nothing had changed. Any other exit code is a failure, with the reason on stderr, and the last good installers stay in place. Two runs at once wait for each other.

It leaves these in the output folder. The names stay the same in every version:

- `w27-smp-installer.exe` and `w27-smp-installer.dmg`, for new players
- `w27-smp.mrpack`, which installers update from. Prism Launcher and the Modrinth App can open it too, but those players don't get the Update button.
- `latest.json`, written last, with the version number, the sizes and the checksums

#### Where it runs

On any Linux machine, including the Oracle ARM server and a GitHub Actions Ubuntu runner. It makes the Mac file without a Mac. It can't run on Vercel, which has no `xorriso` or `hfsprogs`, so a dashboard there should ask the server to run it.

1. Install Go 1.27.5 or newer from https://go.dev/dl/. An older Go from 1.21 on also works, because it fetches the right one.
2. Run `sudo apt-get install -y xorriso hfsprogs`.

The machine needs to reach `proxy.golang.org` the first time, and `meta.fabricmc.net` whenever the Minecraft or Fabric version changes. It never downloads the mods themselves.

#### Other files in the pack folder

All of these are optional.

- `installer.json`:
  - `id` names the game folder and the launcher's version. **Never change it** once friends have installed the pack, or they get a second copy.
  - `server` is the world that Play goes into: a `name`, and an `address` such as `203.0.113.5` or `play.example.com:25565`. Anyone can read it here. With no address, the game opens on its title screen.
  - `memoryMB` sets the game's memory on a first install, and 0 keeps the launcher's default.
  - `updates` and `home` say where installers look for the newest pack and the newest installer. Any https address works.
  - `needs` goes up when the pack uses something that older installers can't do. Those then ask for the new installer.
- `icon.png`: 128 by 128 pixels, shown in the window and in the launcher.
- `overrides/`: files to ship inside the installer, such as `overrides/config/some-mod.toml`. A mod that isn't on Modrinth can go in `overrides/mods/`, if its licence lets you pass it on.
- `fabric-profile.json`: the build fetches this itself when it's missing or for another version.

## What the installer does

1. It stops with a clear message if the Minecraft Launcher is open, or has never been used on that computer.
2. It downloads the mods from Modrinth, four at a time, and checks each one against its SHA-512. Nothing in the game folder changes until every file has passed.
3. It puts them in `modpacks/w27-smp` inside the Minecraft folder. The usual `mods` and `saves` folders are never touched.
4. It adds a version called `w27-smp` to the launcher, which is Fabric plus "join this server". Someone who starts one of their own worlds from the launcher's list still gets that world.
5. It adds the server to the multiplayer list of that version. On a first install it also carries over the player's keys, sound and video settings from their usual game.
6. It adds the launcher profile. Other profiles and settings carry over, and a copy of the original list is kept beside it as `launcher_profiles.json.before-w27-smp`. It covers both the minecraft.net launcher and the Microsoft Store one.

It works with the official Minecraft Launcher on 64-bit Windows 10 or 11 and on macOS 13 or newer, Apple silicon or Intel.

### Why the mods are downloaded and not bundled

Each mod has its own licence, and some limit who may pass copies on. Sodium's is PolyForm Shield, for example. Modrinth's rules let a pack link to any file hosted there, so linking needs no permission from each author. It also keeps the installer small and counts as a download for the author.

## What has been tested

| Tested | Still needs a real computer |
| --- | --- |
| Install, update, repair, offline and failure cases, as automated tests | The `.exe` on real Windows, including the blue box |
| The Mac installer with real downloads from Modrinth, into an empty Minecraft folder, and an update in place | The `.dmg` on a second Mac |
| Every mod's own requirements and conflicts, compared across the whole list | Starting Minecraft with the finished version and joining the server from the launcher's Play button |
| The window's text in every state | |

Run the automated tests with `go test ./...`. GitHub runs them before every release.

## How the code is laid out

- `pack/`: the mod list and the checks on it
- `internal/install/`: the install itself
- `internal/source/`: finding the newest pack
- `internal/ui/`: what the window says
- `site/`: the friends' download page
- `.github/workflows/`: `release.yml` builds and publishes, and `try.yml` tries the newest installers on Windows and Macs when you start it by hand
- `cmd/installer/`: the Windows and Mac windows
- `cmd/build/` and `internal/macapp/`: the build command, the Mac app and the disk image

It uses `glaze` and `purego` for the Mac window and `winres` for the Windows icon. The closest ready-made installer, `twilight-games/modpack-installer`, was looked at first. It installs Quilt and not Fabric, doesn't check downloads, and has had no real work since January 2023.
