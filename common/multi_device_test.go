package common

import (
	"fmt"
	"testing"
)

func TestRemoveDuplicateDivce(t *testing.T) {
	list := []Device{
		{
			DeviceName:   "Tesla T4",
			DeviceMemory: 15546,
			DeviceType:   "GPU",
			DeviceVendor: "nividia",
		},
		{
			DeviceName:   "Tesla T4",
			DeviceMemory: 15103,
			DeviceType:   "GPU",
			DeviceVendor: "nividia",
		},
		{
			DeviceName:   "Tesla T4",
			DeviceMemory: 23589,
			DeviceType:   "GPU",
			DeviceVendor: "nividia",
		},
		{
			DeviceName:   "Tesla T4",
			DeviceMemory: 23421,
			DeviceType:   "GPU",
			DeviceVendor: "nividia",
		},
	}

	fmt.Printf("lsit info:%v\n", list)

	retList := removeDuplicateDevice(list)
	if len(retList) != 2 {
		t.Fatalf("check failed")
	}
	fmt.Printf("lsit info:%v\n", retList)

}
