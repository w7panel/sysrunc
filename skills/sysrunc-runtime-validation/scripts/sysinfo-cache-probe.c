/* sysinfo 缓存验收探针：静态编译后在隔离容器内运行。
 * 参数：调用次数、调用间隔（微秒）、comm（free 或 native）。
 * 只读取 sysinfo，不修改 cgroup 或挂载。 */
#define _GNU_SOURCE
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/sysinfo.h>
#include <time.h>
#include <unistd.h>

static double seconds(struct timespec t) { return t.tv_sec + t.tv_nsec / 1e9; }

int main(int argc, char **argv) {
    if (argc != 4) {
        fprintf(stderr, "usage: %s calls interval_us free|native\n", argv[0]);
        return 2;
    }
    int calls = atoi(argv[1]), delay = atoi(argv[2]);
    if (calls <= 0 || calls > 1000000 || delay < 0 ||
        (strcmp(argv[3], "free") && strcmp(argv[3], "native"))) return 2;
    if (prctl(PR_SET_NAME, argv[3])) { perror("PR_SET_NAME"); return 3; }
    struct timespec begin, end;
    struct sysinfo info = {0};
    unsigned long long min = ~0ULL, max = 0, first = 0, last = 0;
    int failures = 0, last_errno = 0;
    clock_gettime(CLOCK_MONOTONIC, &begin);
    for (int i = 0; i < calls; i++) {
        if (sysinfo(&info)) { failures++; last_errno = errno; }
        else {
            last = (unsigned long long)info.totalram * info.mem_unit;
            if (!i) first = last;
            if (last < min) min = last;
            if (last > max) max = last;
        }
        if (delay) usleep(delay);
    }
    clock_gettime(CLOCK_MONOTONIC, &end);
    printf("{\"calls\":%d,\"name\":\"%s\",\"failures\":%d,\"errno\":%d,"
           "\"seconds\":%.6f,\"first_total\":%llu,\"last_total\":%llu,"
           "\"min_total\":%llu,\"max_total\":%llu}\n",
           calls, argv[3], failures, last_errno, seconds(end)-seconds(begin), first, last, min, max);
    return failures ? 1 : 0;
}
