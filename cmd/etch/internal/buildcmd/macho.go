package buildcmd

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
)

// WriteUniversal combines thin 64-bit Mach-O executables into a single fat
// universal binary with 16 KiB slice alignment, without needing lipo.
func WriteUniversal(outPath string, slicePaths ...string) error {
	const (
		fatMagic   = 0xcafebabe
		machO64LE  = 0xfeedfacf
		alignShift = 14 // 2^14 = 16 KiB (required for Apple Silicon pages)
	)
	type slice struct {
		cpuType    uint32
		cpuSubtype uint32
		data       []byte
	}
	slices := make([]slice, 0, len(slicePaths))
	for _, p := range slicePaths {
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if len(data) < 12 || binary.LittleEndian.Uint32(data[0:4]) != machO64LE {
			return fmt.Errorf("%s is not a 64-bit little-endian Mach-O executable", p)
		}
		slices = append(slices, slice{
			cpuType:    binary.LittleEndian.Uint32(data[4:8]),
			cpuSubtype: binary.LittleEndian.Uint32(data[8:12]),
			data:       data,
		})
	}
	if len(slices) == 0 {
		return fmt.Errorf("WriteUniversal: no input slices")
	}

	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, [2]uint32{fatMagic, uint32(len(slices))})

	offset := uint32(1 << alignShift)
	alignMask := uint32((1 << alignShift) - 1)
	offsets := make([]uint32, len(slices))
	for i, s := range slices {
		offsets[i] = offset
		_ = binary.Write(&buf, binary.BigEndian, [5]uint32{
			s.cpuType,
			s.cpuSubtype,
			offset,
			uint32(len(s.data)),
			alignShift,
		})
		offset = (offset + uint32(len(s.data)) + alignMask) &^ alignMask
	}
	for i, s := range slices {
		if pad := int(offsets[i]) - buf.Len(); pad > 0 {
			buf.Write(make([]byte, pad))
		}
		buf.Write(s.data)
	}
	return os.WriteFile(outPath, buf.Bytes(), 0o755)
}
