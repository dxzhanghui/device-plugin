package natives

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path"
	"strings"
	"time"

	"gitlab.yellow.virtaitech.com/orion-k8s-integration/orionctl/v3"
	"gitlab.yellow.virtaitech.com/orion-k8s-integration/orionctl/v3/api"
	"gitlab.yellow.virtaitech.com/virtaitech/k8s-device-plugin/common"
	"google.golang.org/grpc"
	pluginapi "k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1"
)

// // 定义结构体来映射 JSON 数据
// type Device struct {
// 	DeviceName         string `json:"device_name"`
// 	DeviceMemory       int64  `json:"device_memory"`
// 	DeviceType         string `json:"device_type"`
// 	DeviceVendor       string `json:"device_vendor"`
// 	DeviceSpecificName string
// }

// type ResponseData struct {
// 	ReportedList []Device `json:"reported_list"`
// }

// type APIResponse struct {
// 	Code int          `json:"code"`
// 	Data ResponseData `json:"data"`
// }

// func GetDeviceList(controllerAddr string) ([]Device, error) {

// 	var deviceList = make([]Device, 0)

// 	// url := "http://orion-controller.orion:9123/v2/devices/devicenames?includeDeviceMemory=true"
// 	url := fmt.Sprintf("http://%s/v2/devices/devicenames?includeDeviceMemory=true", controllerAddr)
// 	slog.Debug(fmt.Sprintf("GetDeviceList get url:%s", url))
// 	resp, err := http.Get(url)
// 	if err != nil {
// 		return deviceList, err
// 	}
// 	defer resp.Body.Close()

// 	body, err := ioutil.ReadAll(resp.Body)
// 	if err != nil {
// 		return deviceList, err
// 	}

// 	var apiResponse APIResponse
// 	err = json.Unmarshal(body, &apiResponse)
// 	if err != nil {
// 		return deviceList, err
// 	}

// 	for _, device := range apiResponse.Data.ReportedList {
// 		device.DeviceName = strings.ReplaceAll(device.DeviceName, " ", "-")
// 		fmt.Printf("设备名称: %s, 内存: %dMB, 类型: %s, 厂商: %s\n",
// 			device.DeviceName, device.DeviceMemory, device.DeviceType, device.DeviceVendor)
// 	}

// 	deviceList = apiResponse.Data.ReportedList
// 	// for i := range deviceList {
// 	// 	deviceInfo := deviceList[i]
// 	// 	gmem := deviceInfo.DeviceMemory
// 	// 	cardGmem := estimateVRAM(gmem)
// 	// 	cardGmemStr := fmt.Sprintf("%dg", cardGmem)

// 	// 	deviceList[i].DeviceSpecificName = strings.ReplaceAll(deviceList[i].DeviceName, " ", "-")
// 	// 	deviceList[i].DeviceSpecificName = deviceList[i].DeviceSpecificName + "-" + cardGmemStr
// 	// }

// 	return deviceList, nil
// }

// // 根据controller返回的实际显存大小去推算显卡显存规格
// func EstimateVRAM(actualMB int64, gmemList []int64) int64 {
// 	actualGB := float64(actualMB) / 1024

// 	defaultGmemList := []int64{4, 6, 8, 12, 16, 24, 32, 40, 48, 64, 80, 96}
// 	// 常见显存规格（单位 GB）
// 	if len(gmemList) == 0 {
// 		gmemList = defaultGmemList
// 		// for i, num := range gmemList {
// 		// 	gmemList[i] = num * 1024
// 		// }
// 	}
// 	slog.Debug(fmt.Sprintf("Get gmemList:%v", gmemList))
// 	// 遍历规格，找到最接近并大于等于实际显存的规格
// 	for _, size := range gmemList {
// 		if actualGB <= float64(size) {
// 			slog.Debug(fmt.Sprintf("find:%d in gmem list", size))
// 			return size
// 		}
// 	}

// 	//如果在meta的配置里面没找到对应值的话从常规显卡里面的值去找
// 	for _, size := range defaultGmemList {
// 		if actualGB <= float64(size) {
// 			slog.Warn(fmt.Sprintf("find:%d in default gmem list", size))
// 			return size
// 		}
// 	}

// 	// 如果没有匹配规格，返回最大规格
// 	slog.Warn(fmt.Sprintln("No size matched"))
// 	return gmemList[len(gmemList)-1]
// }

func NewNativeDeviceSpecificModelPlugin(meta common.DeviceMeta, deviceInfo common.Device, extendType int) common.OrionPlugin {
	return &NativeDeviceSpecificModelPlugin{
		stop:             make(chan interface{}),
		health:           make(chan *pluginapi.Device),
		socket:           pluginapi.DevicePluginPath + "native_" + strings.ToLower(deviceInfo.DeviceSpecificName) + "_" + strings.ToLower(meta.DeviceType) + "_count.sock",
		server:           nil,
		orionEventCh:     make(chan struct{}, 1),
		nativeDevice:     []*pluginapi.Device{},
		meta:             &meta,
		pluginDeviceInfo: &deviceInfo,
		orionExtendType:  extendType,
	}

}

// report the specific card model to k8s
type NativeDeviceSpecificModelPlugin struct {
	common.BasePlugin
	stop   chan interface{}
	health chan *pluginapi.Device
	socket string
	server *grpc.Server
	//added by orion
	orionEventCh     chan struct{}
	nativeDevice     []*pluginapi.Device
	meta             *common.DeviceMeta
	pluginDeviceInfo *common.Device

	orionExtendType int
}

func (n *NativeDeviceSpecificModelPlugin) ListAndWatch(empty *pluginapi.Empty, server pluginapi.DevicePlugin_ListAndWatchServer) error {
	server.Send(&pluginapi.ListAndWatchResponse{Devices: n.nativeDevice})

	for {
		select {
		case <-n.stop:
			return nil
		case <-n.health:
			server.Send(&pluginapi.ListAndWatchResponse{Devices: n.nativeDevice})
		case <-n.orionEventCh: // MODIFIED: orion device event
			slog.Info(fmt.Sprintf("update native device,devicetype:%s，native devices:%s", n.meta.DeviceType, n.nativeDevice))
			err := server.Send(&pluginapi.ListAndWatchResponse{Devices: n.nativeDevice})
			if err != nil {
				slog.Error(fmt.Sprintf("err sending device %s native count allocate info,err %v", n.DeviceType(), err))
				os.Exit(1)
			}
		}
	}
}

func (n *NativeDeviceSpecificModelPlugin) cleanup() error {
	if err := os.Remove(n.socket); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Serve starts the gRPC server and register the device plugin to Kubelet
func (n *NativeDeviceSpecificModelPlugin) Start() error {
	if err := n.start(); err != nil {
		return fmt.Errorf("start device plugin err: %v", err)
	}

	slog.Info(fmt.Sprintf("Starting to serve on socket %v", n.socket))
	prefix := n.meta.NativeCount
	resourceName := ""
	// prefixStr := strings.Split(resourceName, "/")
	if strings.Contains(prefix, "/") {
		resourceName = prefix + "-" + n.pluginDeviceInfo.DeviceSpecificName
	} else {
		resourceName = prefix + "/" + n.pluginDeviceInfo.DeviceSpecificName
	}

	if err := n.Register(pluginapi.KubeletSocket, resourceName); err != nil {
		n.Stop()
		slog.Error(fmt.Sprintf("NativeDeviceSpecificModelPlugin regrister resource:%s failed with error:%v", resourceName, err))
		return fmt.Errorf("register resource %s err: %v", resourceName, err)
	}
	slog.Info(fmt.Sprintf("Registered resource %s", resourceName))
	return nil
}

// Register registers the device plugin for the given resourceName with Kubelet.
func (n *NativeDeviceSpecificModelPlugin) Register(kubeletEndpoint, resourceName string) error {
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

func (n *NativeDeviceSpecificModelPlugin) start() error {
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

	{ // MODIFIED: subscribe to orion device events
		orionctl.SubServers(func(servers []*api.FullServerInfoDto) {
			var devices []*pluginapi.Device
			slog.Info(fmt.Sprintf("get servers: %v", servers))
			for _, server := range servers {
				slog.Info(fmt.Sprintf("get server info:%v", server))
				if common.GetNodeNameFromServer(server) != orionctl.MyNodeName {
					continue
				}

				for _, native := range server.Status.NativeDevices {
					if native.IsMasked {
						continue
					}
					if native.DeviceMeta.Type != n.meta.DeviceType {
						continue
					}

					slog.Info(fmt.Sprintf("get device name:%s  pluginDeviceInfo.deviceName:%s", native.DeviceMeta.Name, n.pluginDeviceInfo.DeviceName))
					if native.DeviceMeta.Name != n.pluginDeviceInfo.DeviceName {
						continue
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
			slog.Info(fmt.Sprintf("get devices: %v", devices))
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

func (n *NativeDeviceSpecificModelPlugin) Stop() error {
	if n.server == nil {
		return nil
	}

	n.server.Stop()
	n.server = nil
	close(n.stop)

	return n.cleanup()
}

func (n *NativeDeviceSpecificModelPlugin) DeviceType() string {
	return n.meta.DeviceType
}
