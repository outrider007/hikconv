package convert

import (
	"encoding/binary"
	"io"
	"time"

	"github.com/outrider007/hikconv/internal/lang"
)

// Čas v MP4 se počítá od 1. 1. 1904 UTC.
var mp4Epoch = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)

// setMP4Times zapíše čas vzniku do mvhd a do tkhd a mdhd všech stop.
//
// Přes ffmpeg to nejde: -movflags use_metadata_tags, který je nutný pro
// com.apple.quicktime.creationdate, zapíše creation_time podruhé jako textový tag.
func setMP4Times(f io.ReadWriteSeeker, t time.Time) error {
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	seconds := uint64(t.Sub(mp4Epoch) / time.Second)
	found := false
	if err := patchBoxes(f, 0, size, seconds, &found); err != nil {
		return err
	}
	if !found {
		return lang.NewError("ve výstupu chybí hlavička mvhd", "the mvhd header is missing in the output")
	}
	return nil
}

func patchBoxes(f io.ReadWriteSeeker, pos, end int64, seconds uint64, found *bool) error {
	for pos+8 <= end {
		var head [16]byte
		if err := readAt(f, pos, head[:8]); err != nil {
			return err
		}
		size, body := int64(binary.BigEndian.Uint32(head[:4])), pos+8
		switch size {
		case 0:
			size = end - pos
		case 1:
			if err := readAt(f, pos, head[:]); err != nil {
				return err
			}
			size, body = int64(binary.BigEndian.Uint64(head[8:])), pos+16
		}
		if size < body-pos || size > end-pos {
			return lang.NewError("výstup má poškozenou strukturu MP4", "the MP4 structure of the output is damaged")
		}

		switch kind := string(head[4:8]); kind {
		case "moov", "trak", "mdia":
			if err := patchBoxes(f, body, pos+size, seconds, found); err != nil {
				return err
			}
		case "mvhd", "tkhd", "mdhd":
			if err := patchTimes(f, body, seconds); err != nil {
				return err
			}
			*found = *found || kind == "mvhd"
		}
		pos += size
	}
	return nil
}

// patchTimes přepíše creation_time a modification_time, které následují po verzi a příznacích.
func patchTimes(f io.ReadWriteSeeker, body int64, seconds uint64) error {
	var version [1]byte
	if err := readAt(f, body, version[:]); err != nil {
		return err
	}
	var b []byte
	for range 2 {
		if version[0] == 1 {
			b = binary.BigEndian.AppendUint64(b, seconds)
		} else {
			b = binary.BigEndian.AppendUint32(b, uint32(seconds))
		}
	}
	if _, err := f.Seek(body+4, io.SeekStart); err != nil {
		return err
	}
	_, err := f.Write(b)
	return err
}

func readAt(f io.ReadSeeker, pos int64, b []byte) error {
	if _, err := f.Seek(pos, io.SeekStart); err != nil {
		return err
	}
	_, err := io.ReadFull(f, b)
	return err
}
