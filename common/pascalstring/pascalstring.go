package pascalstring

import (
	"erupe-ce/common/byteframe"
	"erupe-ce/common/stringsupport"
)

// Uint8 writes x as a null-terminated string with a uint8 length prefix. If t
// is true the string is first encoded to Shift-JIS (accented Latin characters
// are transliterated to ASCII where possible).
func Uint8(bf *byteframe.ByteFrame, x string, t bool) {
	if t {
		x = string(stringsupport.UTF8ToSJIS(x))
	}
	bf.WriteUint8(uint8(len(x) + 1))
	bf.WriteNullTerminatedBytes([]byte(x))
}

// Uint16 writes x as a null-terminated string with a uint16 length prefix. If
// t is true the string is first encoded to Shift-JIS (accented Latin characters
// are transliterated to ASCII where possible).
func Uint16(bf *byteframe.ByteFrame, x string, t bool) {
	if t {
		x = string(stringsupport.UTF8ToSJIS(x))
	}
	bf.WriteUint16(uint16(len(x) + 1))
	bf.WriteNullTerminatedBytes([]byte(x))
}

// Uint32 writes x as a null-terminated string with a uint32 length prefix. If
// t is true the string is first encoded to Shift-JIS (accented Latin characters
// are transliterated to ASCII where possible).
func Uint32(bf *byteframe.ByteFrame, x string, t bool) {
	if t {
		x = string(stringsupport.UTF8ToSJIS(x))
	}
	bf.WriteUint32(uint32(len(x) + 1))
	bf.WriteNullTerminatedBytes([]byte(x))
}
