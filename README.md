# hikconv
[![M8ven Score](https://m8ven.ai/badge/mcp/outrider007-hikconv-7xnqvn?v=e2b25d67715c73327cdfd4017d3ef060)](https://m8ven.ai/mcp/outrider007-hikconv-7xnqvn?s=readme)

**English** · [Česky](README.cs.md)

Turns encrypted recordings from your Hikvision NVR into ordinary MP4 files that play on a computer or a phone and go straight into
[Immich](https://immich.app). For Linux and Windows, from the command line or by asking Claude.

- Removes the encryption with **your own key**, and leaves out the smart detection (VCA) lines. `--vca` draws them in.
- Lossless by default: the picture is only repackaged, every frame stays identical.
- Can make files smaller when you want, down to less than half with `--plus`.
- Never changes or deletes the originals.
- Takes the date and the camera name from the file name, so Immich sorts the video to the right day and can filter by camera.
- Tells you when a recording is damaged, cut short or has gaps.

Status: early. Developed on Arch Linux and tried on Windows 10, with H.265 and H.264 recordings from one NVR; reports from other models are
welcome. The program speaks English and Czech.

## Install

```sh
git clone https://github.com/outrider007/hikconv && cd hikconv
./install.sh
```

It needs `ffmpeg` 6.1 or newer and Go 1.27, no root. The script asks for the encryption key of your NVR.

For Windows, download `hikconv-windows.zip` from [Releases](https://github.com/outrider007/hikconv/releases/latest): it has the program, the installer and the extension
for Claude Desktop. The steps are in [docs/install.md](docs/install.md).

## Use

```sh
hikconv recording.mp4                    # lossless, saved next to the original
hikconv /path/to/recordings -o /output   # a whole folder with subfolders
hikconv recording.mp4 --plus             # space saving mode
```

Measured on a 4 second 4K clip of 6.55 MB. VMAF estimates perceived quality, 100 is the best.

| Option | Size | VMAF |
| --- | --- | --- |
| *(none)* | 6.50 MB | identical frames |
| `--lossy medium` | 4.84 MB | 94.8 |
| `--plus` | 2.90 MB | 94.1 |

All options, modes and messages: [docs/guide.md](docs/guide.md).

## With Claude

hikconv is also a local MCP server for Claude Desktop and Claude Code. Then you can just write:

> Find the recordings in D:\Cameras and convert yesterday's without loss.

Claude sees file names, paths, sizes, times and results, and these go to the Claude service. The program never gives it the picture or the key.
It works only in the folders you allow, or in all of them when you turn that on, and has no tool that deletes files.

## Limits

- Only H.265 and H.264 video and G.711 audio. Other formats are refused.
- `--vca` draws the lines and areas set in the camera, not the frames around moving people and cars.
- A few overwritten bytes inside a frame show up only as a flaw in the picture, without a warning.

## Responsible use

hikconv is meant for **your own recordings, or those you are allowed to work with, and a key you hold rightfully**. It does not guess or
break keys and does not connect to any device.

- **Do not use it for anything illegal**: not to open recordings you obtained without permission, to spy on people, or to stalk, harass or
  blackmail anyone.
- You are responsible for having the right to record, keep and share the video. When a camera covers a street or a neighbor's
  land, the household exemption of the GDPR usually does not apply.
- Do not publish videos of people without a legal reason or their consent.
- Keep the original when a recording may serve as evidence. A converted file is not a substitute for it.
- Never attach recordings, keys or camera names to a bug report.

This is a free hobby project under the [MIT license](LICENSE): it comes as it is, without any warranty. You use it at your own risk, and the
author is not liable for damage, lost data or misuse.

## Credits

How the encryption works comes from the public project [pyEzvizApi](https://github.com/RenierM26/pyEzvizApi) (Apache-2.0) and from
examining my own recordings; no code was taken over. The details are in [docs/format.md](docs/format.md). The licenses of the libraries are in
`THIRD_PARTY_NOTICES.txt`, which is made by the build and shipped in the packages.

Independent project, not affiliated with or endorsed by Hikvision or Anthropic. Hikvision is a trademark of its owner.
