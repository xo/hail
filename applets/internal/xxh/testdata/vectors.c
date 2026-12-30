/* vectors.c prints the hashes of the library xxHash that TestVectors compares
 * with. Byte i of the data is the low byte of (i * 2654435761) >> 13.
 *
 *   cc -O2 -o /var/tmp/vectors vectors.c -lxxhash && /var/tmp/vectors >vectors.txt
 */
#include <stdio.h>
#include <stdint.h>
#include <xxhash.h>

int main(void) {
	static uint8_t data[5000];
	static const uint64_t seeds[] = {0, 1, 0x9669, 0xfedcba9876543210ULL};
	static const size_t more[] = {511, 512, 513, 1023, 1024, 1025, 1088, 1089, 2047, 2048, 2049, 4096, 4999};
	for (size_t i = 0; i < sizeof data; i++)
		data[i] = (uint8_t)(((uint32_t)i * 2654435761u) >> 13);
	for (size_t k = 0; k < 260 + sizeof more / sizeof *more; k++) {
		size_t n = k < 260 ? k : more[k - 260];
		for (size_t s = 0; s < 4; s++) {
			XXH128_hash_t h = XXH3_128bits_withSeed(data, n, seeds[s]);
			printf("%zu %016llx %016llx %016llx %016llx%016llx\n", n, (unsigned long long)seeds[s],
			       (unsigned long long)XXH64(data, n, seeds[s]),
			       (unsigned long long)XXH3_64bits_withSeed(data, n, seeds[s]),
			       (unsigned long long)h.high64, (unsigned long long)h.low64);
		}
	}
	return 0;
}
