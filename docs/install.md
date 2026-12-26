# Installation

**English** · [Česky](INSTALACE.md)

## What it needs

| What | Why | Required |
| --- | --- | --- |
| ffmpeg and ffprobe 6.1 or newer | writing MP4, compression | yes |
| encryption key of the NVR | decrypting | for encrypted recordings |
| Go 1.27, Python 3 for the packages | building from source | only without a ready-made program |
| Claude Desktop or Claude Code | control by Claude | no |

The key is the stream encryption password set in the NVR or the camera (Stream Encryption).

## Linux

```sh
./install.sh
```

No root needed. The script builds the program (without Go it uses a ready-made `dist/hikconv`), asks for the key, and says when ffmpeg is
missing. Install that yourself:

- Arch: `sudo pacman -S ffmpeg`
- Debian and Ubuntu: `sudo apt install ffmpeg`. Debian 12 and Ubuntu 22.04 have an older version, with which the lossy modes and `--vca` do not work.

| What | Where |
| --- | --- |
| program | `~/.local/share/hikconv/hikconv` |
| key | `~/.local/share/hikconv/.env` |
| link for running it | `~/.local/bin/hikconv` |

## Windows

Tried on Windows 10 with Windows PowerShell 5.1.

1. Download `hikconv-windows.zip` from [Releases](https://github.com/outrider007/hikconv/releases/latest) and unpack it.
2. Open PowerShell in the unpacked folder and run:
   ```powershell
   powershell -ExecutionPolicy Bypass -File install.ps1
   ```
3. Enter the key. When ffmpeg is missing, the script offers to install it with winget.
4. Open a new PowerShell window and try `hikconv --help`.

No administrator rights needed. The program and `.env` with the key go to `%LOCALAPPDATA%\Programs\hikconv`, and that folder is added to PATH.
The program is not digitally signed, so Windows may show a warning at the first start.

## Connecting Claude

Install ffmpeg first, then quit Claude completely and start it again, or it will not find it.

### Claude Desktop on Windows

The package contains the whole program, nothing else has to be installed before it. It is in the zip for Windows and also on its own in Releases.

1. Open Settings → Desktop app → "Manage" next to Extensions → Advanced settings → Extension Developer → Install Extension… and pick
   `hikconv.mcpb`. In older versions it is Settings → Extensions → Advanced settings → Install Extension.
2. Choose the allowed folders, or turn on **All folders**, see [below](#folders).
3. Fill in the encryption key. Leave it empty for recordings without encryption.
4. Turn the extension on.

### Claude Code

Install the program as described above. After `mcp` list the allowed folders; put paths with spaces in quotes.

Linux:

```sh
claude mcp add --scope user hikconv -- ~/.local/bin/hikconv mcp /path/to/recordings /output
```

Windows (PowerShell):

```powershell
claude mcp add --scope user hikconv -- "$env:LOCALAPPDATA\Programs\hikconv\hikconv.exe" mcp D:\Cameras E:\Output
```

Check the connection in Claude Code with `/mcp`.

### Folders

The program reads and writes only in the allowed folders, also for output. When you do not want to list them, turn on **All folders** in the
extension, or write `hikconv mcp --all-folders`. Then:

- Claude can use every folder on the drives of the computer that you can use yourself. What it does is decided only by the approval of tools in
  Claude, see [SECURITY.md](../SECURITY.md).
- On Windows, network folders (`\\server\folder`, also as a mapped drive) still have to be among the allowed ones. On Linux a mounted network
  storage is included.
- The originals stay protected, and there is still no tool that deletes files.

## The key

The program looks for it in this order:

1. the file given with `--env`
2. the environment variable `SIFROVACI_KLIC`
3. `.env` in the folder you start the program from (skipped with a note when it cannot be read or is a folder)
4. `.env` next to the program (the installer puts it here)

The file has one line (the name is Czech for "encryption key"):

```
SIFROVACI_KLIC=your key
```

Write nothing after the key on that line, not even a comment. When you make the file by hand on Linux, run `chmod 600 .env`, so other users of
the computer cannot read it. Do not send the key to anyone and do not write it into a chat.

## Updating

Run the installer again; the key stays. On Windows quit Claude first, otherwise the program file cannot be replaced. Update the Claude Desktop
extension by installing the new `hikconv.mcpb`, then start a new conversation: older ones do not see new options.

## Removing it

This also deletes the stored key. Recordings and converted videos stay.

- Linux: `rm -r ~/.local/share/hikconv ~/.local/bin/hikconv`
- Windows: delete the folder `%LOCALAPPDATA%\Programs\hikconv` and remove it from the Path variable
- Claude Code: `claude mcp remove --scope user hikconv`
- Claude Desktop: remove the extension in the same place where you installed it

## Building

`./build.sh` makes in `dist/`:

| File | What it is |
| --- | --- |
| `hikconv` | program for Linux |
| `hikconv.exe` | program for Windows |
| `hikconv.mcpb` | extension for Claude Desktop on Windows |
| `hikconv-windows.zip` | program, installer, extension and docs for Windows |
| `THIRD_PARTY_NOTICES.txt` | licenses of the libraries, shipped with the program |

Tests: `go test ./...`
