package dos2unix

import "encoding/hex"

// The tables of the code pages, for -iso and the options of a code page.
// Each holds the bytes from 0x80 to 0xff in hexadecimal. A table toISO
// maps a byte of the code page of DOS to ISO-8859-1, for dos2unix, and a
// table fromISO maps a byte of ISO-8859-1 to the code page, for unix2dos.
// A character that the other set lacks becomes a dot. The tables hold what
// dos2unix 7.5.7 gave for each byte on 2026-12-06.
const (
	toISO437 = "c7fce9e2e4e0e5e7eaebe8efeeecc4c5c9e6c6f4f6f2fbf9ffd6dca2a3a52e2e" +
		"e1edf3faf1d1aababf2eacbdbca1abbb2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"2edf2e2e2e2eb52e2e2e2e2e2e2e2e2e2eb12e2e2e2ef72eb02eb72e2eb22ea0"
	fromISO437 = "2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"ffad9b9c2e9d2e2e2e2ea6aeaa2e2e2ef8f1fd2e2ee62efa2e2ea7afacab2ea8" +
		"2e2e2e2e8e8f92802e902e2e2e2e2e2e2ea52e2e2e2e992e2e2e2e2e9a2e2ee1" +
		"85a0832e848691878a8288898da18c8b2ea495a2932e94f62e97a396812e2e98"
	toISO850 = "c7fce9e2e4e0e5e7eaebe8efeeecc4c5c9e6c6f4f6f2fbf9ffd6dcf8a3d8d72e" +
		"e1edf3faf1d1aababfaeacbdbca1abbb2e2e2e2e2ec1c2c0a92e2e2e2ea2a52e" +
		"2e2e2e2e2e2ee3c32e2e2e2e2e2e2ea4f0d0cacbc82ecdcecf2e2e2e2ea6cc2e" +
		"d3dfd4d2f5d5b5fededadbd9fdddafb4adb12ebeb6a7f7b8b0a8b7b9b3b22ea0"
	fromISO850 = "2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"ffadbd9ccfbeddf5f9b8a6aeaaf0a9eef8f1fdfcefe6f4faf7fba7afacabf3a8" +
		"b7b5b6c78e8f9280d490d2d3ded6d7d8d1a5e3e0e2e5999e9debe9ea9aede8e1" +
		"85a083c6848691878a8288898da18c8bd0a495a293e494f69b97a39681ece798"
	toISO860 = "c7fce9e2e3e0c1e7eacae8cdd4ecc3c2c9c0c8f4f5f2daf9ccd5dca2a3d92ed3" +
		"e1edf3faf1d1aababfd2acbdbca1abbb2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"2edf2e2e2e2eb52e2e2e2e2e2e2e2e2e2eb12e2e2e2ef72eb02eb72e2eb22ea0"
	fromISO860 = "2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"ffad9b9c2e2e2e2e2e2ea6aeaa2e2e2ef8f1fd2e2ee62efa2e2ea7afacab2ea8" +
		"91868f8e2e2e2e809290892e988b2e2e2ea5a99f8c992e2e2e9d962e9a2e2ee1" +
		"85a083842e2e2e878a82882e8da12e2e2ea495a293942ef62e97a32e812e2e2e"
	toISO863 = "c7fce9e2c2e0b6e7eaebe8efee2ec0a7c9c8caf4cbcffbf9a4d4dca2a3d9db2e" +
		"a6b4f3faa8b8b3afce2eacbdbcbeabbb2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"2edf2e2e2e2eb52e2e2e2e2e2e2e2e2e2eb12e2e2e2ef72eb02eb72e2eb22ea0"
	fromISO863 = "2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"ffad9b9c989da08fa42ea6aeaa2e2ea7f8f1fda6a1e686faa52ea7afacabada8" +
		"8e2e842e8e8f9280919092942e2ea8952ea52e2e992e992e2e9d2e9e9a2e2ee1" +
		"85a0832e848691878a8288898da18c8b2ea495a2932e94f62e97a396812e2e98"
	toISO865 = "c7fce9e2e4e0e5e7eaebe8efeeecc4c5c9e6c6f4f6f2fbf9ffd6dcf8a3d82e2e" +
		"e1edf3faf1d1aababf2eacbdbca1aba42e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"2edf2e2e2e2eb52e2e2e2e2e2e2e2e2e2eb12e2e2e2ef72eb02eb72e2eb22ea0"
	fromISO865 = "2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"ffad2e9caf2e2e2e2e2ea6aeaa2e2e2ef8f1fd2e2ee62efa2e2ea72eacab2ea8" +
		"2e2e2e2e8e8f92802e902e2e2e2e2e2e2ea52e2e2e2e992e9d2e2e2e9a2e2ee1" +
		"85a0832e848691878a8288898da18c8b2ea495a2932e94f69b97a396812e2e98"
	toISO1252 = "2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebf" +
		"c0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedf" +
		"e0e1e2e3e4e5e6e7e8e9eaebecedeeeff0f1f2f3f4f5f6f7f8f9fafbfcfdfeff"
	fromISO1252 = "2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e" +
		"a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebf" +
		"c0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedf" +
		"e0e1e2e3e4e5e6e7e8e9eaebecedeeeff0f1f2f3f4f5f6f7f8f9fafbfcfdfeff"
)

// codeTable returns the table of the code page cp, in the direction of
// unix2dos when toDOS is true. It returns nil for a code page that has no
// table.
func codeTable(cp int, toDOS bool) []byte {
	var s string
	switch {
	case cp == 437 && !toDOS:
		s = toISO437
	case cp == 437:
		s = fromISO437
	case cp == 850 && !toDOS:
		s = toISO850
	case cp == 850:
		s = fromISO850
	case cp == 860 && !toDOS:
		s = toISO860
	case cp == 860:
		s = fromISO860
	case cp == 863 && !toDOS:
		s = toISO863
	case cp == 863:
		s = fromISO863
	case cp == 865 && !toDOS:
		s = toISO865
	case cp == 865:
		s = fromISO865
	case cp == 1252 && !toDOS:
		s = toISO1252
	case cp == 1252:
		s = fromISO1252
	default:
		return nil
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil
	}
	return b
}
