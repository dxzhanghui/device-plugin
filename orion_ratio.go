package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"gitlab.yellow.virtaitech.com/orion-k8s-integration/orionctl/v3"
	"gitlab.yellow.virtaitech.com/orion-k8s-integration/orionctl/v3/api"
	"google.golang.org/grpc"
	pluginapi "k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1"

	"gitlab.yellow.virtaitech.com/virtaitech/k8s-device-plugin/common"
)

type OrionRatioPlugin struct {
	common.BasePlugin

	meta common.DeviceMeta

	pluginDeviceInfo *common.Device
	extendDeviceType bool
}

func (m *OrionRatioPlugin) DeviceType() string {
	return m.meta.DeviceType
}

func NewOrionRatioPlugin(meta common.DeviceMeta, deviceInfo *common.Device, extendResource bool) *OrionRatioPlugin {
	if extendResource && deviceInfo == nil {
		slog.Error("invalid device info")
		os.Exit(1)
	}

	if meta.RatioUnit <= 0 {
		meta.RatioUnit = 1
	}
	plugin := &OrionRatioPlugin{
		meta:             meta,
		pluginDeviceInfo: deviceInfo,
		extendDeviceType: extendResource,
	}

	var resourceName string
	var socketPath string
	if extendResource {
		prefix := meta.OrionXRatio
		if strings.Contains(prefix, "/") {
			resourceName = prefix + "-" + deviceInfo.DeviceSpecificName
		} else {
			resourceName = prefix + "/" + deviceInfo.DeviceSpecificName
		}

		socketPath = pluginapi.DevicePluginPath + "virtaitech_" + strings.ToLower(deviceInfo.DeviceSpecificName) + "_" + strings.ToLower(meta.DeviceType) + "_ratio.sock"
	} else {
		resourceName = meta.OrionXRatio
		socketPath = pluginapi.DevicePluginPath + "virtaitech_" + strings.ToLower(meta.DeviceType) + "_ratio.sock"
	}

	plugin.BasePlugin = common.BasePlugin{
		ResourceName: resourceName,
		SocketFile:   socketPath,
		Server:       grpc.NewServer(),
		Srv:          plugin,
		StopCh:       make(chan struct{}),
		ActiveCh:     make(chan map[string]common.GPUInfo),
	}

	orionctl.SubServers(func(servers []*api.FullServerInfoDto) {
		gpuM := make(map[string]common.GPUInfo)
		for _, server := range servers {
			for _, pGPU := range server.Status.OrionXDevices {
				if orionOnlyLocalvGPUFlag || (pGPU.DeviceMeta.Type == "NPU" && pGPU.DeviceMeta.VirtualizationMode != common.VirtualizationMode_FlexibleVirtualized) {
					if err := plugin.CheckCurrentServer(); err != nil {
						slog.Warn(fmt.Sprintf("check currrent server failed, err: %s", err.Error()))
						continue
					}

					serverNodeName := server.Labels[orionctl.ServerNodeLabel]
					if orionctl.MyNodeName != serverNodeName {
						slog.Debug(fmt.Sprintf("report only local vGPU flag set, filter out all devices, current: %s, out: %s", orionctl.MyNodeName, serverNodeName))
						continue
					}
				}

				if pGPU.IsMasked || pGPU.DeviceMeta.Type != meta.DeviceType {
					continue
				}
				if extendResource && deviceInfo != nil {
					if pGPU.DeviceMeta.Name != deviceInfo.DeviceName {
						continue
					}
					// 同一种卡不同显存规格匹配
					// realMemory := pGPU.Memory
					realMemory := pGPU.DeviceStatic.Memory
					found, size := common.GetGmemSize(int64(realMemory), deviceInfo.DeviceSizeList)
					if !found {
						slog.Error(fmt.Sprintf("real memory size:%d not found in:%v", realMemory, deviceInfo.DeviceSizeList))
						continue
					} else {
						slog.Debug(fmt.Sprintf("[%s] real memory %d founded size:%d in:%v", resourceName, realMemory, size, deviceInfo.DeviceSizeList))
					}
					if size != deviceInfo.DeviceSize {
						slog.Error(fmt.Sprintf("[%s] get memory size:%d mismatch with deviceSize:%d", resourceName, size, deviceInfo.DeviceSize))
						continue
					}
				}
				health := pluginapi.Healthy
				if pGPU.HealthCheck != nil && pGPU.HealthCheck.Unhealthy {
					health = pluginapi.Unhealthy
				}

				if pGPU.Ratio != 0 {
					gpuM[pGPU.DeviceID] = common.GPUInfo{
						Count:  int(pGPU.Ratio) / meta.RatioUnit,
						Health: health,
					}
				} else {
					gpuM[pGPU.DeviceID] = common.GPUInfo{
						Count:  100 / meta.RatioUnit,
						Health: health,
					}
				}
			}
		}

		plugin.UpdateCacheDevices(gpuM)
	})

	return plugin
}

// ListAndWatch lists devices and update that list according to the health status
func (m *OrionRatioPlugin) ListAndWatch(e *pluginapi.Empty, s pluginapi.DevicePlugin_ListAndWatchServer) error {
	for {
		select {
		case <-m.StopCh:
			return nil

		case <-m.ActiveCh:
			gpuM := m.GetCacheDevices()
			devices := []*pluginapi.Device{}
			for uuid, m := range gpuM {
				for i := 0; i < m.Count; i++ {
					devices = append(devices, &pluginapi.Device{
						ID:     uuid + "-" + strconv.Itoa(i),
						Health: m.Health,
					})
				}
			}

			slog.Info(fmt.Sprintf("[%s][%s] change orion vGPU ratio to %d", m.meta.DeviceType, m.ResourceName, len(devices)))
			if err := s.Send(&pluginapi.ListAndWatchResponse{Devices: devices}); err != nil {
				slog.Error(fmt.Sprintf("[%s] err sending device %s orion ratio allocate info,err %v", m.ResourceName, m.DeviceType(), err))
				os.Exit(1)
			}
		}
	}
}

// Allocate which return list of devices.
func (m *OrionRatioPlugin) Allocate(ctx context.Context, reqs *pluginapi.AllocateRequest) (*pluginapi.AllocateResponse, error) {
	responses := pluginapi.AllocateResponse{}
	for _, req := range reqs.ContainerRequests {

		ratio := len(req.DevicesIDs)
		response := pluginapi.ContainerAllocateResponse{
			Envs: map[string]string{
				common.UserNameReplace("ORION_RATIO"):       strconv.Itoa(ratio),
				common.UserNameReplace("ORION_DEVICE_TYPE"): m.meta.DeviceType,
			},
		}

		responses.ContainerResponses = append(responses.ContainerResponses, &response)

		slog.Debug(fmt.Sprintf("allocate device req: %v, resp: %v", req, &response))
	}

	slog.Info(fmt.Sprintf("[%s] allocate %d devices", m.ResourceName, len(reqs.ContainerRequests)))

	return &responses, nil
}
