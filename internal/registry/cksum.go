package registry

// Cksum is the POSIX cksum(1) CRC of data. vmgen derives a VM's default ssh port from it, so the Go and bash versions pick the same one.
func Cksum(data []byte) uint32 {
	var table [256]uint32
	for i := range table {
		c := uint32(i) << 24
		for j := 0; j < 8; j++ {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		table[i] = c
	}
	var crc uint32
	for _, b := range data {
		crc = crc<<8 ^ table[byte(crc>>24)^b]
	}
	for n := len(data); n != 0; n >>= 8 {
		crc = crc<<8 ^ table[byte(crc>>24)^byte(n)]
	}
	return ^crc
}

// CksumStr is the POSIX cksum(1) CRC of a string.
func CksumStr(s string) uint32 { return Cksum([]byte(s)) }
