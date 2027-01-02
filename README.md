# ARC Mod Manager

Browse and edit Xbox 360 packages from **Iron Man (2008)** and create custom
suit slots for [Iron Man Recomp](https://github.com/NitroGear504-1/Iron-Man-Recomp).
You can save an edited copy of a single package or distribute individual changes
as a small `.arcmod` patch. The installer backs up each affected package in your
working folder before replacing the game copy. Keep that folder to restore originals.

**Co-creators** · [NitroGear504](https://github.com/NitroGear504-1) proposed the
project and maintains this repository. [Wastelander121](https://github.com/Wastelander121)
wrote the original application, including the package editor, patch installer
and suit preview tools.

No game files are included. You need your own extracted copy of the game.

## Use

1. Start `ArcModManager.exe` (Windows 10 or 11, 64-bit). It is one
   file: nothing has to be installed, and it never uses the internet.
2. **Set working folder**: your changes, patches, exports and the originals of
   patched packages go there.
3. **Open game folder**: the one with `Default.xex` and `IronMan.pkg` in it.
4. Change objects, then **Create game patch**.
5. **Install patches**, then **Install**. Close the game first.

### A single package

**Open single package** opens one `.pkg` file without the rest of the game.
Change what is in it, then **Save a copy** writes a complete new package. The
file you opened is never changed, and your changes are still there when you open
it again. You can also drop a `.pkg` file on the window or on the program.
If `CoreGameCode.pkg` is in the same folder, or the game was open before, the
values of entities show their names.

With a game folder open, **Save a copy of this package** does the same.

### New suits for Iron Man Recomp

With a suit package open, such as `IronMan.pkg` or `IronMan_Classic.pkg`, change
its textures or models and choose **Save as suit**. It makes a folder such as
`Suits\GoldMarkI` next to the `IronMan.exe` of Iron Man Recomp, with

- the changed package, under a file name that no other suit has,
- `suit.txt` with the name and the description,
- `suit.ini` with the film for the menu, the suits that the armor, repulsors, power
  system, auxiliary weapon and thrusters are from, and the special ability,
- the film. Arc makes it from the model with your changes: the suit lowers its arms
  and turns around in 6 seconds, in the blue of the game's films or in its own colors.
  It has the stops, lines, ruler and picture boxes of those films, but the text is the
  name, the stats and the ability of your suit. The suit is dull in it. **Shine** makes it
  mirror the lights around it. **Preview** plays it first. **A film file** takes any other film instead,
  and **Make** there makes one from a picture or a video,
- a PNG with the name of the package: the hologram, the still picture of the suit that
  the menu shows while its parts are chosen. Arc makes it from the model too, with a
  clear background and 269 x 456 like the largest of the game. **Preview** shows it,
  and **A picture** takes one of your own.

The suit is in the suit selection menu after the next start, in addition to the
suits of the game. Both text files can be changed by hand.

The holograms of the suits of the game are textures in `UI_MissionSetup.pkg`: open that package and search for `Evolution_Suits`. Its
name ends in `defaultsuit` for the Mark III, `flightsuit` for the Mark II,
`classicsuit`, `tinsuit` for the Classic Mark I, `granovsuit` for the Extremis,
`hulksuit`, `silversuit` or `ultimatesuit`.

### Films

**Films** plays the `.sfd` films of the game, with every language of their sound,
and saves single pictures, all pictures and the sound. **Open film** or dropping a
`.sfd` file on the window plays any other one.

**Make a film** makes a new `.sfd` file from

- one picture, for as long as you like, such as a still picture for the suit menu,
- many pictures (PNG, JPG, DDS), one after the other by the numbers in their names,
- a GIF, another `.sfd` film or MPEG-1 video,
- any other video, such as MP4, if there is an `ffmpeg.exe` next to
  `ArcModManager.exe`, in the working folder or in the `PATH`. It is not included.

The sound can be that of the video or a WAV or MP3 file. Films for the suit menu
are 272 x 448 without sound. Films are files of their own and not part of patches:
to replace one of the game, put the new file in the place of the old one, and keep
a copy of the old one.

## What it can do

| Kind | Preview | Export | Replace or edit |
| --- | --- | --- | --- |
| Textures | All formats, sizes and channels | PNG, DDS | PNG, JPG, DDS |
| Models | Textured 3D view, bones, edges | GLB with bones and weights, OBJ | OBJ |
| Materials | Textures and parameters | Raw | Parameters |
| Sounds | XMA and MP3, up to 8 channels | WAV with all channels, MP3 when stereo | Stereo MP3 sounds, by an MP3 file |
| Films | Video and every language | PNG pictures, WAV | New `.sfd` films |
| Scripts | Lua with highlighting | Lua | Built-in editor |
| Settings: registries, entities, classes | Property tree with search | Raw | Every value |
| Text tables | Property list | Raw | Every line |
| Everything else | Hex, float and text view | Raw | Raw file, or single numbers |

- **Copies** makes the same change to identical copies of an object in other
  packages, as levels bring their own copies of what they share.
- **Patches** only hold the objects you changed. When the size of an object
  stays the same, they only hold the bytes that differ, so two patches can change
  different values of the same registry.
- **Installing** builds every package from the original one, checks the result
  and then swaps the file. Turning a patch off and installing again undoes it.
  **Restore original game** puts every file back, byte for byte.

## Roadmap

The GPU viewport is being tested in local development builds. The table below
tracks that work separately from the features available in this repository.

| Viewport work | Status | What we are checking |
| --- | --- | --- |
| GPU-01 through GPU-08 | Tested locally | OpenGL model preview, level layouts, terrain, default positions, baked lighting and shadows. The latest tests cover Escape, First Flight, Frozen Ship and Flying Base on a GTX 950. |
| GPU-09 | In development | Read the textures assigned to level materials, improve close-up terrain and check which meshes can use baked light maps. |
| GPU-10 | Planned | Check placement and navigation across more levels, including rooftops, bridges and ship decks. Report collision-only objects separately. |
| GPU-11 | Planned | Reduce loading times and video memory use. Check repeated level changes on a 2 GB graphics card. |
| GPU-12 | Planned | Test more graphics cards, the software fallback and the layout on small displays. |

ARC uses its own preview shaders. Lighting can differ from the game, especially
on objects without a second set of texture coordinates for baked light maps.
Running the original Xbox 360 shaders is a separate research project.

### Modding priorities

The first goal is to make it easy to create a suit, try it in Iron Man Recomp
and remove it without disturbing other mods.

- **Package recovery** — Test interrupted installs and verify restored files byte for byte.
- **Patch management** — Show conflicts and dependencies before installing or updating mods.
- **Model import** — Bring rigged GLB files back from Blender with their bones, weights, UVs and materials. Evaluate FBX support afterward.
- **Textures and materials** — Check mipmaps, alpha, normal maps and shared references before saving.
- **Custom suits** — Verify previews and holograms, then test adding, updating and removing a separate suit slot in Iron Man Recomp.
- **Usability and releases** — Check keyboard navigation, small windows and the existing editors. Test a clean installation and document the steps.

## Limits

- OBJ files have no bone weights. Each vertex takes those of the nearest vertex
  of the old mesh, so keep new shapes close to the old ones. The set of bones a
  mesh can use stays as it was.
- XMA sounds can be played and exported, but not replaced, as there is no free
  encoder for them. That is most effects and all speech. Most music is MP3.
- Packages keep their size as long as new content has room. If a file has to
  grow, the installer says so. Larger content needs more memory in the game.
- Havok data (animations, collision), shaders and particle effects have no editor
  of their own, only the raw view.

## How it is made

There is no web page, browser or framework in it. `ui.go`, `canvas.go`, `font.go`
and `view3d.go` draw the window, `window_windows.go` and `audio_windows.go` are
all that knows about Windows, and `ops.go` is what the buttons do. If something
breaks, the details are in `%APPDATA%\Arc Mod Manager\crash.txt`.

## Build

Install [Go](https://go.dev/dl) 1.22 or later and run `Build.bat`. There are no
other build dependencies. The checked-in Windows icon and version resource
can be regenerated with Python and Pillow using
`python tools/make_icon.py icon_windows_amd64.syso`.

`go test ./...` runs the tests. Those that need the game look for it in the
folder named by the environment variable `IMGAME`, and are skipped without it.

[docs/FORMATS.md](docs/FORMATS.md) describes the file formats.

## License

GPL-3.0-only, see [LICENSE](LICENSE). The package, texture and mesh layouts build
on the suit converter of Iron Man Recomp (GPL-3.0-only). The XMA decoder in
`xma.go` and `xmadata.go` is a port of the one in FFmpeg, and the MP3 decoder in
`mp3.go` and `mp3data.go` uses its tables. These four files are
LGPL-2.1-or-later, see [LICENSES/LGPL-2.1.txt](LICENSES/LGPL-2.1.txt).

This is an unofficial fan project. It is not connected to Marvel, SEGA or Secret
Level.
