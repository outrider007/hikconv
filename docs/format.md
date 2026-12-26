# The recording format

What hikconv relies on. Checked on 4K H.265 and H.264 recordings from one NVR; other models may differ. The way the encryption works comes from
[pyEzvizApi](https://github.com/RenierM26/pyEzvizApi), the rest from examining recordings. No Hikvision software was taken apart.

## Container

- A 40 byte header starting with `IMKH`, then an MPEG program stream.
- `0xE0` video, `0xC0` G.711 µ-law audio (8 kHz, mono), `0xBD` private data including VCA, `0xBC` stream map.
- The stream map gives the type of the video: `0x24` is H.265, `0x1B` H.264. Other types are refused.
- It gives the type of the sound too: `0x91` in these recordings, `0x90` is G.711 A-law. ffmpeg takes unknown types for A-law
  and makes noise of them, so hikconv leaves such sound out.
- The header must stay on the input of ffmpeg, otherwise ffmpeg takes the audio for MP2.
- An H.265 frame has 3 slices, an H.264 frame one. Only the first PES packet of a frame has a PTS (the one with the VPS or SPS for key frames). The frame rate varies, about 20 fps.
- Files usually end in the middle of a PES packet.
- When the time goes back, ffmpeg takes it for an overflow of the 33 bit counter and spoils the times of the whole output. hikconv therefore rewrites
  the times after such a jump. In a recording without jumps they stay as they are.
- In some recordings the times of the sound are 2³¹ higher than those of the picture. After subtracting that they fit within tens of
  milliseconds, so hikconv corrects it without a warning.

## Encryption

Only packets with PES `scrambling_control` = 2 are encrypted, with AES-128-ECB. The key is the password, padded with zeros or cut to 16 bytes.

- **H.265 video:** after the 2 byte NAL header, the first 4096 bytes in whole 16 byte blocks. Blocks continue across PES packets. The rest of the NAL is
  readable.
- **H.264 video:** the same, but from the first byte of the NAL, so the header is encrypted too. A NAL shorter than 16 bytes is readable.
- **Audio:** all whole 16 byte blocks of every packet.
- Encrypted and plain P frames alternate; IDR frames and the VPS, SPS and PPS are encrypted.
- An encrypted NAL starts only at the beginning of a PES payload with `00 00 00 01`. A `00 00 01` inside encrypted data is a coincidence.
- In H.264 the first encrypted NAL after a stream map has to be an SPS (`67`) with a known profile, or the key frame when the SPS is readable.
- A decrypted VPS starts with `40 01 0c 01 ff ff`. This is how the key is checked, at every encrypted VPS. When it fits only some
  of them, the picture is left out up to the next one where it does.

## Detection lines (VCA)

They are in the `0xBD` packets whose contents start with `00 03`, about one for every other frame. After `23 25 00 02 00 00 00 00` comes the number
of shapes (1 byte) and a zero, then the shapes:

| Bytes | Meaning |
| --- | --- |
| 1 | `00` a line, `40` a closed area |
| 1 | number of points × 8 |
| 1 | number of the rule |
| 4 for each point | X and Y, 2 bytes each, big endian; the top bit is always 1, the other 15 bits divided by 32768 are the share of the width or height |
| 5 | zeros |

Checked by drawing the shapes over screenshots of the player from two cameras. A camera without rules sends zero shapes. Frames around moving objects
were in no recording, so how they are stored is not known.
