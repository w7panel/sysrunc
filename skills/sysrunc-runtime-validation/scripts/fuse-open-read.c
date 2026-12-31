// 测量挂载文件的 open/close 与 open/read-to-EOF/close 延迟。
// 编译：cc -O2 -static -o fuse-open-read fuse-open-read.c
// 运行：./fuse-open-read /proc/sys/kernel/ostype read 100
#define _POSIX_C_SOURCE 200809L

#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

static long monotonic_ns(void)
{
	struct timespec now;
	if (clock_gettime(CLOCK_MONOTONIC, &now) != 0) {
		perror("clock_gettime");
		exit(1);
	}
	return now.tv_sec * 1000000000L + now.tv_nsec;
}

static int compare_long(const void *left, const void *right)
{
	long a = *(const long *)left;
	long b = *(const long *)right;
	return (a > b) - (a < b);
}

int main(int argc, char **argv)
{
	if (argc != 4) {
		fprintf(stderr, "usage: %s PATH open|read COUNT\n", argv[0]);
		return 2;
	}
	char *end;
	long count = strtol(argv[3], &end, 10);
	if (*end || count < 1 || count > 10000) {
		fprintf(stderr, "COUNT must be between 1 and 10000\n");
		return 2;
	}
	int read_data = strcmp(argv[2], "read") == 0;
	if (!read_data && strcmp(argv[2], "open") != 0) {
		fprintf(stderr, "mode must be open or read\n");
		return 2;
	}
	long *latency = calloc((size_t)count, sizeof(*latency));
	if (latency == NULL) {
		perror("calloc");
		return 1;
	}
	char buffer[65536];
	for (long i = 0; i < count; i++) {
		long start = monotonic_ns();
		int fd = open(argv[1], O_RDONLY | O_CLOEXEC);
		if (fd < 0) {
			perror("open");
			return 1;
		}
		if (read_data) {
			ssize_t size;
			do {
				size = read(fd, buffer, sizeof(buffer));
			} while (size > 0);
			if (size < 0) {
				perror("read");
				return 1;
			}
		}
		if (close(fd) != 0) {
			perror("close");
			return 1;
		}
		latency[i] = monotonic_ns() - start;
	}
	qsort(latency, (size_t)count, sizeof(*latency), compare_long);
	long total = 0;
	for (long i = 0; i < count; i++)
		total += latency[i];
	printf("%s %s n=%ld mean=%.3fms p50=%.3fms p95=%.3fms max=%.3fms\n",
	       argv[1], argv[2], count, (double)total / count / 1e6,
	       latency[count / 2] / 1e6, latency[count * 95 / 100] / 1e6,
	       latency[count - 1] / 1e6);
	free(latency);
	return 0;
}
