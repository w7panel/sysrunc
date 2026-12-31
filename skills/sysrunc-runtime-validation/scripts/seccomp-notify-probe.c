/* 验证 PID 1/exec 的真实通知：fs 期望 256 MiB，deny 期望 EACCES，plain 为对照。
 * 使用 free 进程名匹配现有 sysinfo 虚拟化规则；hold 用于常驻验收容器。 */
#include <errno.h>
#include <stdio.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/sysinfo.h>
#include <unistd.h>

int main(int argc, char **argv) {
    if (prctl(PR_SET_NAME, "free") != 0)
        return 2;
    struct sysinfo info;
    int result = sysinfo(&info);
    int error = errno;
    int seccomp = prctl(PR_GET_SECCOMP);
    unsigned long long ram = result ? 0 : (unsigned long long)info.totalram * info.mem_unit;
    printf("pid=%d seccomp=%d sysinfo_rc=%d errno=%d totalram=%llu\n",
           getpid(), seccomp, result, result ? error : 0, ram);
    fflush(stdout);
    if (argc < 2)
        return 2;
    int passed = 0;
    if (!strcmp(argv[1], "deny"))
        passed = result == -1 && error == EACCES;
    if (!strcmp(argv[1], "fs"))
        passed = result == 0 && ram == 268435456 && seccomp == 2;
    if (!strcmp(argv[1], "plain"))
        passed = result == 0 && ram != 268435456;
    if (!passed)
        return 3;
    if (argc > 2 && !strcmp(argv[2], "hold"))
        for (;;)
            pause();
    return 0;
}
