/* Deterministic NVML ABI fixture. Built only by the Windows test suite. */
#include <stdint.h>
#include <string.h>
#define EXPORTED __declspec(dllexport) int
static int opened;
EXPORTED nvmlInit_v2(void) { return ++opened == 1 ? 0 : 1; }
EXPORTED nvmlShutdown(void) { return --opened; }
EXPORTED fixtureIsOpen(void) { return opened; }
EXPORTED nvmlDeviceGetCount_v2(unsigned *n) { *n=3; return !opened; }
EXPORTED nvmlDeviceGetHandleByIndex_v2(unsigned i, uintptr_t *d) { *d=i+1; return i==1; }
EXPORTED nvmlDeviceGetName(uintptr_t d, char *out, unsigned size) {
    if (size < 8) return 1;
    memcpy(out, "Fixture", 8);
    return 0;
}
EXPORTED nvmlDeviceGetMemoryInfo(uintptr_t d, uint64_t *mem) {
    mem[0]=8ULL<<30;
    mem[1]=6ULL<<30;
    mem[2]=d==1 ? 2ULL<<30 : UINT64_MAX;
    return 0;
}
EXPORTED nvmlDeviceGetUtilizationRates(uintptr_t d, unsigned *out) {
    out[0]=d==1 ? 12 : 101;
    out[1]=50;
    return 0;
}
EXPORTED nvmlDeviceGetEncoderUtilization(uintptr_t d, unsigned *v, unsigned *period) {
    *v=49; *period=1000;
    return d!=1;
}
/* No decoder metric on this fixture, even though other metrics are valid. */
