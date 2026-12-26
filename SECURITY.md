# Security

hikconv runs with the rights of your account and works with files only. It opens no network port and connects to no device.

- **The key** stays in `.env` or in the settings of the Claude Desktop extension. The program does not print it, does not give it to ffmpeg, and removes it
  from everything it sends to Claude.
- **Folders:** through Claude it reads and writes only in the folders you allowed, with links followed to their real place. The command line has no
  such limit.
- **All folders** (off by default) removes that limit for the drives of the computer. A hidden instruction in a text Claude reads could then make it
  list recordings anywhere, save an MP4 anywhere you can write, and with `force` replace an earlier output. Turn it on only when you check what
  Claude does. On Windows, network folders stay limited to the allowed ones, because opening a foreign one already sends your
  sign-in data. On Linux a mounted network storage counts as any other folder.
- **Originals** are never replaced, not even with `--force`. There is no tool that deletes files.
- **Claude** gets file names, paths, sizes, times and results. If the names tell too much, use the command line instead.
- **ffmpeg** reads the contents of the recordings. Keep it up to date, and be careful with files from people you do not trust.
- On Windows, a link to a network folder placed inside an allowed folder can make the computer contact that server. Allow only folders you
  control.

## Reporting

Please use GitHub's private vulnerability reporting. Never attach real recordings, keys or camera names.
