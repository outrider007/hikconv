# Guide

**English** · [Česky](NAVOD.md)

How to install it is in [install.md](install.md). Messages are in Czech on a Czech system and in English elsewhere; `HIKCONV_LANG=en` or `cs` overrides it.

## What it does

- Decrypts a recording from the NVR and saves it as ordinary MP4. H.265 stays H.265 and H.264 stays H.264; the lossy modes always save H.265.
- Leaves out the private data of the camera. The detection lines (VCA) are not in the picture unless you ask for them with `--vca`.
- Converts one file or a whole folder with subfolders. Other files in the folder are skipped.
- Keeps the picture unchanged, or makes it smaller when you ask.
- Writes the date, the camera name and the maker (Hikvision) into the video. The date and the name are taken from the file name.
- Checks the result (number of frames and length) and warns about damaged or missing parts.
- Never changes the originals, and never replaces an existing output unless you allow it.

## Command line

```sh
hikconv recording.mp4                    # lossless, saved next to the original
hikconv /path/to/recordings -o /output   # a whole folder with subfolders
hikconv recording.mp4 --plus             # space saving mode, much smaller file
hikconv recording.mp4 --lossy strong     # stronger lossy compression
```

On Windows only the paths differ. Put paths with spaces in quotes, **without a backslash at the end**:

```powershell
hikconv "D:\My cameras" -o "E:\Converted videos"
```

Ctrl+C stops the conversion and removes the unfinished file. Run the same command again and finished files are skipped.

| Option | What it does |
| --- | --- |
| `-o FOLDER` | where to save, otherwise next to the original |
| `--lossy light`, `medium`, `strong` | lossy compression (CRF 26, 28, 32) |
| `--crf N` | your own strength 1–51, a higher number means a smaller file |
| `--plus` | space saving mode, turns on `--lossy medium` by itself |
| `--vca` | draw the detection lines and areas into the picture, turns on `--lossy light` by itself |
| `--audio flac`, `aac`, `none` | lossless sound (default), small, or none |
| `--camera NAME` | camera name for the video details, otherwise from the file name |
| `--tz ZONE` | time zone of the recordings, e.g. `Europe/Prague`; otherwise that of the computer |
| `--env FILE` | file with the key |
| `--force` | replace an existing output |
| `--json` | result as JSON, for scripts |
| `--version` | version of the program |

The exit code is 0 when all is well (also when a folder has no recordings), 1 when something failed, 2 for wrong usage.

Windows PowerShell 5.1 can spoil accented letters when you save the output of `--json` to a file. Run
`[Console]::OutputEncoding = [Text.Encoding]::UTF8` first.

### Output names

| Mode | Name |
| --- | --- |
| lossless | `recording_h265.mp4`, from H.264 `recording_h264.mp4` |
| `--lossy medium` | `recording_h265_crf28.mp4` |
| `--plus` | `recording_h265plus_crf28.mp4` |
| `--vca` | `recording_h265_vca_crf26.mp4` |

With `-o` everything goes directly into that folder, without subfolders. Two recordings of the same name are refused; convert them separately.

## Which mode to choose

Measured on a 4 second 4K clip (original 6.55 MB). VMAF estimates perceived quality, 100 is the best.

| Option | Size | VMAF |
| --- | --- | --- |
| *(none)* | 6.50 MB | identical frames |
| `--lossy light` | 5.89 MB | 95.5 |
| `--lossy medium` | 4.84 MB | 94.8 |
| `--lossy strong` | 3.11 MB | 92.7 |
| `--plus` | 2.90 MB | 94.1 |
| `--plus --lossy strong` | 1.69 MB | 91.7 |

- **Why lossless is not smaller:** the camera already saves compressed video. Encoding it again without loss made the sample about 17 times bigger.
- **`--plus`** is similar to H.265+: fewer key frames, which saves most on a still background. The result is ordinary H.265. Seeking is a
  little slower.
- **Lossy modes are slow.** On a four core computer 4K takes about 4 to 5 times longer than the recording itself. Lossless is done almost
  at once.
- **Keep the original** when it may matter as evidence.

### Detection lines (VCA)

`--vca` draws the lines and areas set in the camera in blue, like the Hikvision player. The picture has to be encoded again, so it is lossy and slow.

- A recording without any lines ends with an error, the others in the folder are converted.
- The frames around moving people and cars are not drawn.

## With Claude

Write in your own words what you want:

- "Find the recordings in D:\Cameras."
- "Convert yesterday's recordings without loss to E:\Output."
- "Make these three smaller with the space saving mode."
- "How far is it?" or "Cancel it."

| Tool | What it does |
| --- | --- |
| `list_recordings` | finds recordings, shows size, date and finished outputs next to the original |
| `start_conversion` | converts in the background, with the same modes as the command line |
| `job_status` | progress, results, warnings and errors |
| `cancel_job` | cancels a conversion, finished files stay |

- Claude sees names, paths, sizes, times and results. These go to the Claude service. The program never gives it the picture or the key.
- The program works only in the allowed folders, or on all drives when you turn on **All folders**, see [install.md](install.md#folders). It has no tool that deletes files. An existing output is replaced only with `force`.
- One file is converted at a time, also when Claude is open in several windows. Ask Claude about the progress, it does not report by itself.
- For Immich, Claude knows that the maker is `Hikvision` and the model is the camera name. When the file name does not contain the camera, it should ask you which one it is, and convert each camera separately.
- Closing Claude cancels the conversion and clears the list of jobs. Finished files stay.
- claude.ai in a browser cannot use it, because it has no access to files on your computer.

## Immich

Upload the resulting MP4. Browsers and phones without H.265 get a version Immich makes itself, according to its settings.

The date comes from a name like `…_20260110101500_20260110102000_….mp4`, so do not rename recordings before converting them.

In the search filters the maker is `Hikvision` and the model is the camera name. An NVR puts the name into the file name: `NVR_Yard_NVR_2026…` gives
`Yard`. Names like `20260110_2026…` do not contain it, so say it yourself. It applies to all the files in that command:

```sh
hikconv 20260110_20260110101500_20260110102000_1.mp4 --camera "Yard"
```

Videos converted by an older version have neither. Convert them again with `--force` and upload the new files.

## When something does not work

| Message | What to do |
| --- | --- |
| ffmpeg and ffprobe were not found | install ffmpeg and open a new terminal, or restart Claude |
| the encryption key is missing | fill in `.env`, see [install.md](install.md#the-key) |
| the encryption key does not fit | look for typos, and whether the key in the NVR changed since the recording |
| part of the recording cannot be decrypted | that part is missing in the output: the data is damaged, or the key changed during the recording; for a changed key download the time after the change separately and convert it with the new key |
| the output already exists | it is already converted; `--force` replaces it |
| unsupported video format | the recording is neither in H.265 nor in H.264 |
| the video format changes during the recording | the camera was switched between H.264 and H.265; download the part before and after separately |
| the VCA lines cannot be read | the camera stores them in a way the program does not know, or they are damaged; convert without `--vca` |
| there are no VCA lines | the camera has no detection lines set; convert without `--vca` |
| quotation mark inside a path | leave out the backslash before the closing quote |
| leads to a network storage | add the network folder to the allowed folders, **All folders** covers only the drives of the computer |
| not a Hikvision recording | the file has another format, maybe it is already converted |
| the last frame was incomplete | normal, the NVR cuts the end of the file; only that frame is missing |
| the recording is damaged | what could be read is converted; try to download it from the NVR again |
| maybe it was not downloaded completely | the picture ends sooner than the file name says; download it again |
| the last … s could not be read | the end is missing in the output; try to download it from the NVR again |
| the time stamps do not follow each other | the program put them in order so that the picture plays, for example after a restart of the camera; the real time and length may differ |
| the time in the name is in the hour that is repeated | the length cannot be checked for certain when summer time ends; compare it with the NVR |
| there are gaps in the picture | the camera did not record then, or data is missing; compare with playback in the NVR |
| the beginning cannot be played | the recording does not start with a key frame; download it with a start a few seconds earlier |
| the sound is in an unsupported format | only G.711 is supported, the output is without that sound; set G.711 in the camera for new recordings |
| the modification date could not be set | harmless, common on network drives; the date is inside the MP4 |
| cannot be read | the file or folder was skipped: missing rights, another program is using it, or a bad disk |
| no sound in a player | the player does not know FLAC, convert with `--audio aac` |

The program notices missing parts and larger damage, but not everything: a few overwritten bytes inside a frame show up only as a flaw in the
picture, without a warning. Play the result of an important recording, and keep the original.

A file `*.part.mp4` is an unfinished conversion. It stays only after the program was killed, or when the finished result could not be saved
under its name. In that case the program says where it is: rename it, or delete it after a new conversion.
