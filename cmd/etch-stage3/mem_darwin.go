//go:build darwin && cgo

package main

/*
#include <mach/mach.h>

static uint64_t etch_task_phys_footprint(void) {
	task_vm_info_data_t vmInfo;
	mach_msg_type_number_t count = TASK_VM_INFO_COUNT;
	if (task_info(mach_task_self(), TASK_VM_INFO, (task_info_t)&vmInfo, &count) != KERN_SUCCESS) {
		return 0;
	}
	return (uint64_t)vmInfo.phys_footprint;
}
*/
import "C"

func processFootprintBytes() uint64 {
	return uint64(C.etch_task_phys_footprint())
}
