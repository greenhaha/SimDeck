package core

/*
#include <mach/mach.h>
#include <sys/sysctl.h>
static unsigned long long budget(int *pressure) {
    size_t len=sizeof(*pressure);
    sysctlbyname("kern.memorystatus_vm_pressure_level",pressure,&len,NULL,0);
    mach_port_t host=mach_host_self();
    vm_statistics64_data_t vm;
    mach_msg_type_number_t count=HOST_VM_INFO64_COUNT;
    kern_return_t ret=host_statistics64(host,HOST_VM_INFO64,(host_info64_t)&vm,&count);
    mach_port_deallocate(mach_task_self(), host);
    if(ret!=KERN_SUCCESS) return 0;
    return ((unsigned long long)vm.free_count+vm.inactive_count)*vm_page_size;
}
static void memoryStats(unsigned long long *resident, unsigned long long *swap) {
    mach_task_basic_info_data_t info;
    mach_msg_type_number_t count=MACH_TASK_BASIC_INFO_COUNT;
    if (task_info(mach_task_self(), MACH_TASK_BASIC_INFO, (task_info_t)&info, &count)==KERN_SUCCESS)
        *resident=info.resident_size;
    struct xsw_usage sw;
    size_t size=sizeof(sw);
    if (sysctlbyname("vm.swapusage",&sw,&size,NULL,0)==0) *swap=sw.xsu_used;
}
*/
import "C"

func memoryBudget() (uint64, bool) {
	var p C.int
	bytes := C.budget(&p)
	return uint64(bytes) >> 20, p > 1
}

func processStats(v object) {
	var rss, swap C.ulonglong
	C.memoryStats(&rss, &swap)
	if rss > 0 {
		v["rssMiB"] = uint64(rss) >> 20
	}
	v["hostSwapMiB"] = uint64(swap) >> 20
}
