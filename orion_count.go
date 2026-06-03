package main

import (
	"context"
	"encoding/json"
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

type OrionCountPlugin struct {
	common.BasePlugin

	OrionControllerAddr string
	extraMnts           []*pluginapi.Mount
	extraEnvs           map[string]string
	meta                common.DeviceMeta

	pluginDeviceInfo *common.Device
	extendDeviceType bool
}

func (m *OrionCountPlugin) DeviceType() string {
	return m.meta.DeviceType
}

func NewOrionCountPlugin(meta common.DeviceMeta, orionAddr, mntStr, envStr string, deviceInfo *common.Device, extendResource bool) *OrionCountPlugin {
	if extendResource && deviceInfo == nil {
		slog.Error("invalid device info")
		os.Exit(1)
	}

	extraMntMap := map[string]string{}
	if err := json.Unmarshal([]byte(mntStr), &extraMntMap); err != nil {
		slog.Error(fmt.Sprintf("Failed to parse extra env: %s", err))
		os.Exit(1)
	}
	extraMnts := []*pluginapi.Mount{}
	for k, v := range extraMntMap {
		secs := strings.Split(strings.TrimSpace(v), ":")
		readOnly := true
		if len(secs) == 2 {
			switch secs[1] {
			case "ro":
				readOnly = true
			case "rw":
				readOnly = false
			default:
				slog.Error(fmt.Sprintf("invalid mount mode: %s", v))
				os.Exit(1)
			}
		}
		extraMnts = append(extraMnts, &pluginapi.Mount{
			ContainerPath: secs[0],
			HostPath:      k,
			ReadOnly:      readOnly,
		})
	}

	extraEnv := map[string]string{}
	if err := json.Unmarshal([]byte(envStr), &extraEnv); err != nil {
		slog.Error(fmt.Sprintf("Failed to parse extra env: %s", err))
		os.Exit(1)
	}

	plugin := &OrionCountPlugin{
		OrionControllerAddr: orionAddr,
		extraMnts:           extraMnts,
		extraEnvs:           extraEnv,
		meta:                meta,
		pluginDeviceInfo:    deviceInfo,
		extendDeviceType:    extendResource,
	}

	var resourceName string
	var socketPath string
	if extendResource {
		prefix := meta.OrionXCount
		if strings.Contains(prefix, "/") {
			resourceName = prefix + "-" + deviceInfo.DeviceSpecificName
		} else {
			resourceName = prefix + "/" + deviceInfo.DeviceSpecificName
		}

		socketPath = pluginapi.DevicePluginPath + "virtaitech_" + strings.ToLower(deviceInfo.DeviceSpecificName) + "_" + strings.ToLower(meta.DeviceType) + "_count.sock"
	} else {
		resourceName = meta.OrionXCount
		socketPath = pluginapi.DevicePluginPath + "virtaitech_" + strings.ToLower(meta.DeviceType) + "_count.sock"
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
						slog.Debug(fmt.Sprintf("[%s] report only local vGPU flag set, filter out all devices, current: %s, out: %s", resourceName, orionctl.MyNodeName, serverNodeName))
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
						slog.Error(fmt.Sprintf("[%s] real memory size:%d not found in:%v", resourceName, realMemory, deviceInfo.DeviceSizeList))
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
				gpuM[pGPU.DeviceID] = common.GPUInfo{
					Count:  int(pGPU.MaxVDeviceNum),
					Health: health,
				}
			}
		}

		plugin.UpdateCacheDevices(gpuM)
	})

	return plugin
}

// ListAndWatch lists devices and update that list according to the health status
func (m *OrionCountPlugin) ListAndWatch(e *pluginapi.Empty, s pluginapi.DevicePlugin_ListAndWatchServer) error {
	for {
		select {
		case <-m.StopCh:
			return nil
		case <-m.ActiveCh:
			gpuM := m.GetCacheDevices()
			devices := []*pluginapi.Device{}
			if orionForceNumberFlag >= 0 {
				for i := 0; i < orionForceNumberFlag; i++ {
					devices = append(devices, &pluginapi.Device{
						ID:     "force-number-" + strconv.Itoa(i),
						Health: pluginapi.Healthy,
					})
				}
			} else {
				for uuid, m := range gpuM {
					for i := 0; i < m.Count; i++ {
						devices = append(devices, &pluginapi.Device{
							ID:     uuid + "-" + strconv.Itoa(i),
							Health: m.Health,
						})
					}
				}
			}

			slog.Info(fmt.Sprintf("[%s][%s] change orion vGPU count to %d", m.meta.DeviceType, m.ResourceName, len(devices)))
			if err := s.Send(&pluginapi.ListAndWatchResponse{Devices: devices}); err != nil {
				// slog.Error("send device allocate info", "err", err)
				slog.Error(fmt.Sprintf("[%s] send device allocate info failed with err:%v", m.ResourceName, err))
				os.Exit(1)
			}
		}
	}
}

// Allocate which return list of devices.
func (m *OrionCountPlugin) Allocate(ctx context.Context, reqs *pluginapi.AllocateRequest) (*pluginapi.AllocateResponse, error) {
	responses := pluginapi.AllocateResponse{}
	for _, req := range reqs.ContainerRequests {

		deviceCount := len(req.DevicesIDs)
		response := pluginapi.ContainerAllocateResponse{
			Mounts: m.extraMnts,
			Envs: map[string]string{
				common.UserNameReplace("ORION_VGPU"):        strconv.Itoa(deviceCount),
				common.UserNameReplace("ORION_DEVICE_TYPE"): m.meta.DeviceType,
			},
		}

		for k, v := range m.extraEnvs {
			response.Envs[common.UserNameReplace(k)] = v
		}

		responses.ContainerResponses = append(responses.ContainerResponses, &response)

		slog.Debug(fmt.Sprintf("[%s] allocate device req: %v, resp: %v", m.ResourceName, req, &response))
	}

	slog.Info(fmt.Sprintf("[%s] allocate %d devices", m.ResourceName, len(reqs.ContainerRequests)))

	return &responses, nil
}
