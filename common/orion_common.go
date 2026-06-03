package common

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path"
	"time"

	"gitlab.yellow.virtaitech.com/orion-k8s-integration/orionctl/v3"
	"google.golang.org/grpc"
	pluginapi "k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1"
)

type OrionPlugin interface {
	pluginapi.DevicePluginServer
	Start() error
	Stop() error
	DeviceType() string
}

// BasePlugin implements the DevicePlugin interface.
type BasePlugin struct {
	ResourceName string
	SocketFile   string
	Server       *grpc.Server
	Srv          pluginapi.DevicePluginServer
	StopCh       chan struct{}

	ActiveCh chan map[string]GPUInfo
	gpuM     map[string]GPUInfo
}

type GPUInfo struct {
	Count  int
	Health string
}

func (p *BasePlugin) GetDevicePluginOptions(context.Context, *pluginapi.Empty) (*pluginapi.DevicePluginOptions, error) {
	return &pluginapi.DevicePluginOptions{}, nil
}
func (p *BasePlugin) ListAndWatch(e *pluginapi.Empty, s pluginapi.DevicePlugin_ListAndWatchServer) error {
	return nil
}
func (p *BasePlugin) GetPreferredAllocation(context.Context, *pluginapi.PreferredAllocationRequest) (*pluginapi.PreferredAllocationResponse, error) {
	return &pluginapi.PreferredAllocationResponse{}, nil
}
func (p *BasePlugin) Allocate(_ context.Context, in *pluginapi.AllocateRequest) (*pluginapi.AllocateResponse, error) {
	allocations := make([]*pluginapi.ContainerAllocateResponse, len(in.ContainerRequests))
	for i := range allocations {
		allocations[i] = &pluginapi.ContainerAllocateResponse{}
	}
	return &pluginapi.AllocateResponse{
		ContainerResponses: allocations,
	}, nil
}
func (p *BasePlugin) PreStartContainer(context.Context, *pluginapi.PreStartContainerRequest) (*pluginapi.PreStartContainerResponse, error) {
	return &pluginapi.PreStartContainerResponse{}, nil
}

func (p *BasePlugin) Start() error {
	if err := grpcServe(p.SocketFile, p.ResourceName, p.Server, p.Srv); err != nil {
		slog.Error(fmt.Sprintf("Could not start device plugin for '%s': %s", p.ResourceName, err))
		return err
	}
	slog.Info(fmt.Sprintf("Starting to serve '%s' on %s", p.ResourceName, p.SocketFile))

	if err := registerPlugin(p.SocketFile, p.ResourceName); err != nil {
		slog.Error("Could not register device plugin", "error", err)
		p.Stop()
		return err
	}
	slog.Info(fmt.Sprintf("Registered device plugin for '%s' with Kubelet", p.ResourceName))
	return nil
}

// Stop stops the gRPC server.
func (p *BasePlugin) Stop() error {
	if p == nil || p.Server == nil {
		return nil
	}
	slog.Info(fmt.Sprintf("Stopping to serve '%s' on %s", p.ResourceName, p.SocketFile))
	p.Server.Stop()
	if err := os.Remove(p.SocketFile); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (p *BasePlugin) CheckCurrentServer() error {
	// server must have `pod_host_node` label to identifiy it's on current node or not
	_, err := orionctl.GetServerByNodeLabel(orionctl.MyNodeName)
	if err != nil {
		return fmt.Errorf("failed to get node(%s) info from ocenter, maybe node is disabled or configuration is not correct, please check server has {\"%s\": \"$(MY_NODE_NAME)\"} in SERVER_LABELS environment, error: %v", orionctl.MyNodeName, orionctl.ServerNodeLabel, err)
	}

	return nil
}

func (p *BasePlugin) GetCacheDevices() map[string]GPUInfo {
	return p.gpuM
}

// UpdateCacheDevices
// 2024-02-23 发现这里应该避免高频更新
// 做一下 cache，比对一下，如果总量没有发生变化，可以不用推送给 kubelet
func (p *BasePlugin) UpdateCacheDevices(gpuM map[string]GPUInfo) {
	if len(p.gpuM) == len(gpuM) {
		update := false
		for old, oldGPU := range p.gpuM {
			newGPU, exist := gpuM[old]
			if !exist || oldGPU.Count != newGPU.Count || oldGPU.Health != newGPU.Health {
				update = true
				break
			}
		}

		if !update {
			slog.Debug(fmt.Sprintf("[%s] nothing changed, skip", p.ResourceName))
			return
		}
	}

	// 1. 总卡数量变化了，需要推送
	// 2. 某一个张卡的可虚拟化数量变化了（如变更可虚拟卡数场景）
	p.gpuM = gpuM
	select {
	case p.ActiveCh <- gpuM:
	default:
		select {
		case p.ActiveCh <- gpuM:
		case <-p.ActiveCh:
			p.ActiveCh <- gpuM
		}
	}
}

// grpcServe starts the gRPC server of the device plugin.
func grpcServe(socketFile, resourceName string,
	s *grpc.Server, srv pluginapi.DevicePluginServer) error {

	os.Remove(socketFile)
	sock, err := net.Listen("unix", socketFile)
	if err != nil {
		return err
	}

	pluginapi.RegisterDevicePluginServer(s, srv)

	go func() {
		lastCrashTime := time.Now()
		restartCount := 0
		for {
			slog.Info(fmt.Sprintf("Starting GRPC server for '%s'", resourceName))
			err := s.Serve(sock)
			if err == nil {
				break
			}

			slog.Info(fmt.Sprintf("GRPC server for '%s' crashed with error: %v", resourceName, err))

			// restart if it has not been too often
			// i.e. if server has crashed more than 5 times and it didn't last more than one hour each time
			if restartCount > 5 {
				// quit
				slog.Error(fmt.Sprintf("GRPC server for '%s' has repeatedly crashed recently. Quitting", resourceName))
				os.Exit(1)
			}
			timeSinceLastCrash := time.Since(lastCrashTime).Seconds()
			lastCrashTime = time.Now()
			if timeSinceLastCrash > 3600 {
				// it has been one hour since the last crash.. reset the count
				// to reflect on the frequency
				restartCount = 1
			} else {
				restartCount++
			}
		}
	}()

	// Wait for server to start by launching a blocking connexion
	conn, err := dialKubelet(socketFile, 5*time.Second)
	if err != nil {
		return err
	}
	conn.Close()

	return nil
}

// registerPlugin registers the device plugin for the given resourceName with Kubelet.
func registerPlugin(socketFile, resourceName string) error {
	conn, err := dialKubelet(pluginapi.KubeletSocket, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()

	client := pluginapi.NewRegistrationClient(conn)
	reqt := &pluginapi.RegisterRequest{
		Version:      pluginapi.Version,
		Endpoint:     path.Base(socketFile),
		ResourceName: resourceName,
	}

	_, err = client.Register(context.Background(), reqt)
	if err != nil {
		return err
	}
	return nil
}

func dialKubelet(unixSocketPath string, timeout time.Duration) (*grpc.ClientConn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	c, err := grpc.DialContext(ctx, unixSocketPath, grpc.WithInsecure(), grpc.WithBlock(),
		grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
			return net.DialTimeout("unix", addr, timeout)
		}),
	)

	if err != nil {
		return nil, err
	}

	return c, nil
}
