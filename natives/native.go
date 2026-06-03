package natives

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"gitlab.yellow.virtaitech.com/orion-k8s-integration/orionctl/v3"
	"gitlab.yellow.virtaitech.com/orion-k8s-integration/orionctl/v3/api"
	"google.golang.org/grpc"
	pluginapi "k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1"

	"gitlab.yellow.virtaitech.com/virtaitech/k8s-device-plugin/common"
)

func NewNativeCountPlugin(meta common.DeviceMeta, deviceInfo *common.Device, extendResource bool) common.OrionPlugin {
	if extendResource && deviceInfo == nil {
		slog.Error("invalid device info")
		os.Exit(1)
	}

	var socketPath string
	if extendResource {
		socketPath = pluginapi.DevicePluginPath + "native_" + strings.ToLower(deviceInfo.DeviceSpecificName) + "_" + strings.ToLower(meta.DeviceType) + "_count.sock"
	} else {
		socketPath = pluginapi.DevicePluginPath + "native_" + strings.ToLower(meta.DeviceType) + "_count.sock"
		if meta.DeviceType == "GPU" && meta.NativeCount != "" && strings.HasPrefix(meta.NativeCount, "nvidia.com/mig-") {
			index := atomic.AddInt32(&common.MigSocketIndex, 1)
			indexStr := strconv.Itoa(int(index))
			socketPath = pluginapi.DevicePluginPath + "native_" + strings.ToLower(meta.DeviceType) + "_" + indexStr + "_count.sock"
		}
	}
	slog.Debug(fmt.Sprintf("[%s] create socket:%s", meta.NativeCount, socketPath))

	return &NativeDevicePlugin{
		stop:         make(chan interface{}),
		health:       make(chan *pluginapi.Device),
		socket:       socketPath,
		server:       nil,
		orionEventCh: make(chan struct{}, 1),
		nativeDevice: []*pluginapi.Device{},
		meta:         &meta,

		pluginDeviceInfo: deviceInfo,
		extendDeviceType: extendResource,
	}

}

type NativeDevicePlugin struct {
	common.BasePlugin
	stop   chan interface{}
	health chan *pluginapi.Device
	socket string
	server *grpc.Server
	//added by orion
	orionEventCh chan struct{}
	nativeDevice []*pluginapi.Device
	meta         *common.DeviceMeta

	pluginDeviceInfo *common.Device
	extendDeviceType bool
}

func (n *NativeDevicePlugin) ListAndWatch(empty *pluginapi.Empty, server pluginapi.DevicePlugin_ListAndWatchServer) error {
	server.Send(&pluginapi.ListAndWatchResponse{Devices: n.nativeDevice})

	for {
		select {
		case <-n.stop:
			return nil
		case <-n.health:
			server.Send(&pluginapi.ListAndWatchResponse{Devices: n.nativeDevice})
		case <-n.orionEventCh: // MODIFIED: orion device event
			slog.Info(fmt.Sprintf("[%s] update native device,devicetype:%s,native devices:%s", n.ResourceName, n.meta.DeviceType, n.nativeDevice))
			err := server.Send(&pluginapi.ListAndWatchResponse{Devices: n.nativeDevice})
			if err != nil {
				slog.Error(fmt.Sprintf("[%s] err sending device %s native count allocate info,err %v", n.ResourceName, n.DeviceType(), err))
				os.Exit(1)
			}
		}
	}
}

func (n *NativeDevicePlugin) cleanup() error {
	if err := os.Remove(n.socket); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Serve starts the gRPC server and register the device plugin to Kubelet
func (n *NativeDevicePlugin) Start() error {
	if err := n.start(); err != nil {
		return fmt.Errorf("start device plugin err: %v", err)
	}

	var resourceName string
	if n.extendDeviceType {
		prefix := n.meta.NativeCount
		// prefixStr := strings.Split(resourceName, "/")
		if strings.Contains(prefix, "/") {
			resourceName = prefix + "-" + n.pluginDeviceInfo.DeviceSpecificName
		} else {
			resourceName = prefix + "/" + n.pluginDeviceInfo.DeviceSpecificName
		}
	} else {
		resourceName = n.meta.NativeCount
	}
	n.ResourceName = resourceName

	slog.Debug(fmt.Sprintf("native plugin get resource Name:%s socket:%s", resourceName, n.socket))

	if err := n.Register(pluginapi.KubeletSocket, resourceName); err != nil {
		n.Stop()
		return fmt.Errorf("register resource %s err: %v", resourceName, err)
	}
	slog.Info(fmt.Sprintf("Registered resource %s", resourceName))
	return nil
}

// Register registers the device plugin for the given resourceName with Kubelet.
func (n *NativeDevicePlugin) Register(kubeletEndpoint, resourceName string) error {
	conn, err := common.Dial(kubeletEndpoint, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()

	client := pluginapi.NewRegistrationClient(conn)
	reqt := &pluginapi.RegisterRequest{
		Version:      pluginapi.Version,
		Endpoint:     path.Base(n.socket),
		ResourceName: resourceName,
	}
	_, err = client.Register(context.Background(), reqt)
	if err != nil {
		return err
	}
	return nil
}

func (n *NativeDevicePlugin) start() error {
	err := n.cleanup()
	if err != nil {
		return err
	}

	sock, err := net.Listen("unix", n.socket)
	if err != nil {
		return err
	}

	n.server = grpc.NewServer([]grpc.ServerOption{}...)
	pluginapi.RegisterDevicePluginServer(n.server, n)

	go n.server.Serve(sock)

	// Wait for server to start by launching a blocking connection
	conn, err := common.Dial(n.socket, 5*time.Second)
	if err != nil {
		return err
	}
	conn.Close()

	var profile string
	var isMigResourcePlugin bool = false
	if n.meta.DeviceType == "GPU" && n.meta.NativeCount != "" && strings.HasPrefix(n.meta.NativeCount, "nvidia.com/mig-") {
		isMigResourcePlugin = true
	}
	if isMigResourcePlugin {
		profile = strings.TrimPrefix(n.meta.NativeCount, "nvidia.com/mig-")
		if profile == "" {
			slog.Error(fmt.Sprintf("get invalid profile:%s", profile))
			return fmt.Errorf("get invalid profile:%s", profile)
		}
	}

	slog.Debug(fmt.Sprintf("plugin:%s isMigResourcePlugin:%v profile:%s IsMigConfigured:%v", n.meta.NativeCount, isMigResourcePlugin, profile, common.IsMigConfigured))

	{ // MODIFIED: subscribe to orion device events
		orionctl.SubServers(func(servers []*api.FullServerInfoDto) {
			var devices []*pluginapi.Device
			for _, server := range servers {
				slog.Debug(fmt.Sprintf("server.name:%s  orionctlMyNodeName:%s", common.GetNodeNameFromServer(server), orionctl.MyNodeName))
				if common.GetNodeNameFromServer(server) != orionctl.MyNodeName {
					continue
				}

				slog.Debug(fmt.Sprintf("[%s] get native:%v", n.meta.NativeCount, server.Status.NativeDevices))
				for _, native := range server.Status.NativeDevices {
					if native.IsMasked {
						continue
					}

					//mig upload
					slog.Debug(fmt.Sprintf("plugin:%s get deviceType:%s metaType:%s deviceName:%s deviceOptional:%v", n.meta.NativeCount, native.DeviceMeta.Type, n.meta.DeviceType, native.DeviceMeta.Name, native.DeviceOptional))

					// if common.IsMigConfigured {
					// 	if native.DeviceMeta.Type == "GPU" {
					// 		if n.meta.DeviceType != native.DeviceMeta.Type && n.meta.DeviceType != "GPU-MIG" {
					// 			continue
					// 		}
					// 	} else {
					// 		if native.DeviceMeta.Type != n.meta.DeviceType {
					// 			continue
					// 		}
					// 	}
					// } else {
					// 	if native.DeviceMeta.Type != n.meta.DeviceType {
					// 		continue
					// 	}
					// }

					if native.DeviceMeta.Type != n.meta.DeviceType {
						continue
					}

					if common.IsMigConfigured && native.DeviceMeta.Type == "GPU" {
						slog.Debug(fmt.Sprintf("plugin:%s get deviceType:%s deviceName:%s deviceOptional:%v", n.meta.NativeCount, native.DeviceMeta.Type, native.DeviceMeta.Name, native.DeviceOptional))
						if isMigResourcePlugin {
							if native.DeviceOptional == nil || native.DeviceOptional.ChipType != "NVIDIA_MIG" {
								continue
							}

							deviceName := native.DeviceMeta.Name
							pList := strings.Split(deviceName, " ")
							profileName := pList[len(pList)-1]
							slog.Debug(fmt.Sprintf("plugin:%s get profileName:%s profile:%s", n.meta.NativeCount, profileName, profile))
							if profileName != profile {
								continue
							}

						} else {
							if native.DeviceOptional != nil && native.DeviceOptional.ChipType == "NVIDIA_MIG" {
								continue
							}
						}
					}
					if n.extendDeviceType && n.pluginDeviceInfo != nil {
						if native.DeviceMeta.Name != n.pluginDeviceInfo.DeviceName {
							continue
						}
						// 同一种卡不同显存规格匹配
						realMemory := native.Memory
						found, size := common.GetGmemSize(realMemory, n.pluginDeviceInfo.DeviceSizeList)
						if !found {
							slog.Error(fmt.Sprintf("real memory size:%d not found in:%v", realMemory, n.pluginDeviceInfo.DeviceSizeList))
							continue
						}
						if size != n.pluginDeviceInfo.DeviceSize {
							continue
						}
					}
					health := pluginapi.Healthy
					if native.HealthCheck != nil && native.HealthCheck.Unhealthy {
						health = pluginapi.Unhealthy
					}
					devices = append(devices, &pluginapi.Device{
						ID:     native.DeviceID,
						Health: health,
					})
				}
			}
			if common.HasDeviceChanged(n.nativeDevice, devices) {
				n.nativeDevice = devices
				select {
				case n.orionEventCh <- struct{}{}:
				default:
					select {
					case n.orionEventCh <- struct{}{}:
					case <-n.orionEventCh:
						n.orionEventCh <- struct{}{}
					}
				}
			}

		})
	}

	return nil
}

func (n *NativeDevicePlugin) Stop() error {
	if n.server == nil {
		return nil
	}

	n.server.Stop()
	n.server = nil
	close(n.stop)

	return n.cleanup()
}

func (n *NativeDevicePlugin) DeviceType() string {
	return n.meta.DeviceType
}
