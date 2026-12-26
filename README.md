# w27-smp installer

One file that installs a ready-to-play Minecraft version called **w27-smp**, with Fabric and all the mods already in it. Press Play and you're in the world.

## For players

| Windows 10 or 11 | Mac (macOS 13 or newer) |
| --- | --- |
| [**Download for Windows**](https://github.com/vihAan02/minecraft-mod-installer/releases/latest/download/w27-smp-installer.exe) | [**Download for Mac**](https://github.com/vihAan02/minecraft-mod-installer/releases/latest/download/w27-smp-installer.dmg) |

You need Minecraft: Java Edition and its normal launcher from minecraft.net or the Microsoft Store, opened at least once. You don't need Java or Fabric.

1. Quit the Minecraft Launcher, then open the installer and press **Install**.
2. Press **Open the Minecraft Launcher**, then **Play**. The first start takes a few minutes, because the launcher downloads Minecraft itself.
3. The game opens straight in the world. You have to be on the server's whitelist first, so send the owner your Minecraft name.

If you already used some of the mods, their settings come along.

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

## What the installer does

1. It stops with a clear message if the Minecraft Launcher is open, or has never been used on that computer.
2. It downloads the mods from Modrinth, four at a time, and checks each one against its SHA-512. Nothing in the game folder changes until every file has passed.
3. It puts them in `modpacks/w27-smp` inside the Minecraft folder. The usual `mods` and `saves` folders are never touched.
   If the player already used some of these mods in their usual game, those mods' settings are copied over from its `config` folder. It works for any mod: the installer looks at what each mod calls itself and at the file names in its code. When a file fits several mods, the best match gets it, and the names of the mods in the usual `mods` folder help with that. It happens once for each mod, when it first comes to the pack, and never replaces a setting that is already there. If something can't be copied, the installer offers another try before the first start. Settings of mods that aren't in the pack stay behind, apart from a few that can't be told apart by name. Those do nothing.
4. It adds a version called `w27-smp` to the launcher, which is Fabric plus "join this server". Someone who starts one of their own worlds from the launcher's list still gets that world.
5. It adds the server to the multiplayer list of that version. On a first install it also carries over the player's keys, sound and video settings from their usual game.
6. It adds the launcher profile. Other profiles and settings carry over, and a copy of the original list is kept beside it as `launcher_profiles.json.before-w27-smp`. It covers both the minecraft.net launcher and the Microsoft Store one.

It works with the official Minecraft Launcher on 64-bit Windows 10 or 11 and on macOS 13 or newer, Apple silicon or Intel.

### Why the mods are downloaded and not bundled

Each mod has its own licence, and some limit who may pass copies on. Sodium's is PolyForm Shield, for example. Modrinth's rules let a pack link to any file hosted there, so linking needs no permission from each author. It also keeps the installer small and counts as a download for the author.
