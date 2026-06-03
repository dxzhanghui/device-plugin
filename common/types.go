package common

/*
*

			define devices that exposed by orion-controller,e.g.:
		     [
				  {
					 device_type:"GPU",
					 native_count: "nvidia.com/gpu",
					 orionx_count: "virtaitech.com/gpu",
					 orionx_mem: "virtaitech.com/gmem",
					 orionx_ratio: "virtaitech.com/ratio",
	                 "gmem_unit": 1
				  },
				  {
					 device_type:"MLU",
					 native_count: "cambricon.com/mlu",
					 orionx_count: "virtaitech.com/mlu",
					 orionx_mem: "virtaitech.com/mlu-mem",
					 orionx_ratio: "virtaitech.com/mlu-ratio",
	                 "gmem_unit": 1
				  },
				  {
					 device_type:"DCU",
					 native_count: "amd.com/gpu",
					 orionx_count: "virtaitech.com/dcu",
					 orionx_mem: "virtaitech.com/dcu-mem",
					 orionx_ratio: "virtaitech.com/dcu-ratio",
	                 "gmem_unit": 1
				  }

			]
*/
type DeviceMeta struct {
	DeviceType  string `json:"device_type"`
	NativeCount string `json:"native_count"`
	OrionXCount string `json:"orionx_count"`
	OrionXMem   string `json:"orionx_mem"`
	OrionXRatio string `json:"orionx_ratio"`
	GmemUnit    int    `json:"gmem_unit"`
	RatioUnit   int    `json:"ratio_unit"`
}

var DeviceMetaConf []DeviceMeta

const (
	VirtualizationMode_FlexibleVirtualized = "flexible_virtualized"
	VirtualizationMode_TemplateVirtualized = "template_virtualized"
	VirtualizationMode_Native              = "native"
)
