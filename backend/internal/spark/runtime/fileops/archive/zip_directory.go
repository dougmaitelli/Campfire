package archive

import (
	"bytes"
	"encoding/binary"
	"io"
)

type zipDirectory struct {
	offset, length int64
	count          uint64
}

func invalidDirectory() error {
	return invalidArchive("ZIP directory is invalid or exceeds the entry or metadata limit.")
}

// Locate the directory without trusting counts or allocating its declared length.
func locateZIPDirectory(file io.ReaderAt, size int64, maxEntries int, maxMetadata uint64) (zipDirectory, error) {
	var d zipDirectory

	failure := invalidDirectory()
	if size < 22 {
		return d, failure
	}

	end := make([]byte, int(min(size, 65557)))
	if _, err := file.ReadAt(end, size-int64(len(end))); err != nil {
		return d, failure
	}

	index := -1

	for i := len(end) - 22; i >= 0; i-- {
		if binary.LittleEndian.Uint32(end[i:]) == 0x06054b50 && i+22+int(binary.LittleEndian.Uint16(end[i+20:])) == len(end) {
			index = i
			break
		}
	}

	if index < 0 {
		return d, failure
	}

	eocd := end[index:]
	if binary.LittleEndian.Uint16(eocd[4:]) != 0 || binary.LittleEndian.Uint16(eocd[6:]) != 0 {
		return d, failure
	}

	count := uint64(binary.LittleEndian.Uint16(eocd[10:]))
	length := uint64(binary.LittleEndian.Uint32(eocd[12:]))
	offset := uint64(binary.LittleEndian.Uint32(eocd[16:]))
	endPosition := uint64(size - int64(len(end)) + int64(index))

	if count == 65535 || length == 0xffffffff || offset == 0xffffffff {
		var locator [20]byte

		position := int64(endPosition) - 20
		if position < 0 {
			return d, failure
		}

		if _, err := file.ReadAt(locator[:], position); err != nil {
			return d, failure
		}

		if binary.LittleEndian.Uint32(locator[:]) != 0x07064b50 || binary.LittleEndian.Uint32(locator[4:]) != 0 || binary.LittleEndian.Uint32(locator[16:]) != 1 {
			return d, failure
		}

		address := binary.LittleEndian.Uint64(locator[8:])

		endPosition = address
		if position < 56 || address > uint64(position-56) {
			return d, failure
		}

		var record [56]byte
		if _, err := file.ReadAt(record[:], int64(address)); err != nil {
			return d, failure
		}

		if binary.LittleEndian.Uint32(record[:]) != 0x06064b50 || binary.LittleEndian.Uint32(record[16:]) != 0 || binary.LittleEndian.Uint32(record[20:]) != 0 {
			return d, failure
		}

		count, length, offset = binary.LittleEndian.Uint64(record[32:]), binary.LittleEndian.Uint64(record[40:]), binary.LittleEndian.Uint64(record[48:])
	}

	if count > uint64(maxEntries) || length > maxMetadata || offset > uint64(size) || length > uint64(size)-offset || offset+length != endPosition {
		return d, failure
	}

	return zipDirectory{int64(offset), int64(length), count}, nil
}

// Count actual headers before archive/zip allocates metadata. ZIP's declared
// entry count alone is not trustworthy.
func (d zipDirectory) validate(directory io.ReadSeeker) error {
	remaining := d.length

	var actual uint64

	for remaining > 0 {
		var header [46]byte
		if remaining < int64(len(header)) {
			return invalidDirectory()
		}

		if _, err := io.ReadFull(directory, header[:]); err != nil {
			return invalidDirectory()
		}

		if binary.LittleEndian.Uint32(header[:]) != 0x02014b50 {
			return invalidDirectory()
		}

		actual++
		if actual > d.count {
			return invalidDirectory()
		}

		extra := int64(binary.LittleEndian.Uint16(header[28:])) + int64(binary.LittleEndian.Uint16(header[30:])) + int64(binary.LittleEndian.Uint16(header[32:]))

		remaining -= int64(len(header))
		if extra > remaining {
			return invalidDirectory()
		}

		if _, err := directory.Seek(extra, io.SeekCurrent); err != nil {
			return invalidDirectory()
		}

		remaining -= extra
	}

	if actual != d.count {
		return invalidDirectory()
	}

	return nil
}

func checkZIPDirectory(file io.ReaderAt, size int64, maxEntries int, maxMetadata uint64) error {
	d, err := locateZIPDirectory(file, size, maxEntries, maxMetadata)
	if err != nil {
		return err
	}

	return d.validate(io.NewSectionReader(file, d.offset, d.length))
}

// snapshotZIPDirectory returns a compact metadata-only ZIP. The standard reader
// receives only the exact bytes we validated, with a local end record pointing
// at offset zero. Member data offsets are irrelevant: we never open payloads.
func snapshotZIPDirectory(file io.ReaderAt, size int64, maxEntries int) (*bytes.Reader, error) {
	d, err := locateZIPDirectory(file, size, maxEntries, 2<<20)
	if err != nil {
		return nil, err
	}

	if d.count >= 65535 {
		return nil, invalidDirectory()
	}

	data := make([]byte, d.length+22)

	directory := data[:d.length]
	if len(directory) > 0 {
		if _, err := file.ReadAt(directory, d.offset); err != nil {
			return nil, err
		}
	}

	if err := d.validate(bytes.NewReader(directory)); err != nil {
		return nil, err
	}

	end := data[d.length:]
	binary.LittleEndian.PutUint32(end, 0x06054b50)
	binary.LittleEndian.PutUint16(end[8:], uint16(d.count))
	binary.LittleEndian.PutUint16(end[10:], uint16(d.count))
	binary.LittleEndian.PutUint32(end[12:], uint32(d.length))

	return bytes.NewReader(data), nil
}
