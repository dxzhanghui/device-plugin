package common

import (
	"net"
	"reflect"
	"sort"
	"strings"
	"time"

	"gitlab.yellow.virtaitech.com/orion-k8s-integration/orionctl/v3/api"
	"google.golang.org/grpc"
	"k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1"
)

var UserName = "ORION"
var IsMigConfigured bool
var MigSocketIndex int32

const (
	UserNameEnvName = "OPT_UNAME"
	OrionUserName   = "ORION"
)

func UserNameReplace(str string) string {
	return strings.Replace(str, OrionUserName, strings.ToTitle(UserName), -1)
}

func VirtaitechReplace(str string) string {
	if strings.ToLower(UserName) == "orion" {
		return str
	}
	return strings.Replace(str, "virtaitech", strings.ToLower(UserName), -1)
}

const LABEL_POD_HOST_NAME = "pod_host_node"

func GetNodeNameFromServer(serverInfo *api.FullServerInfoDto) string {
	if _, ok := serverInfo.Labels[LABEL_POD_HOST_NAME]; ok && serverInfo.Labels[LABEL_POD_HOST_NAME] != "" {
		return serverInfo.Labels[LABEL_POD_HOST_NAME]
	}
	return serverInfo.ServerName
}

func HasDeviceChanged(old []*v1beta1.Device, new []*v1beta1.Device) bool {
	//include heath change
	if len(old) != len(new) {
		return true
	}

	// Sort the arrays before comparison
	sort.Slice(old, func(i, j int) bool {
		return old[i].ID < old[j].ID
	})
	sort.Slice(new, func(i, j int) bool {
		return new[i].ID < new[j].ID
	})

	for i := 0; i < len(old); i++ {
		if !reflect.DeepEqual(old[i], new[i]) {
			return true
		}
	}
	return false
}

// Dial establishes the gRPC communication with the registered device plugin.
func Dial(unixSocketPath string, timeout time.Duration) (*grpc.ClientConn, error) {
	c, err := grpc.Dial(unixSocketPath, grpc.WithInsecure(), grpc.WithBlock(),
		grpc.WithTimeout(timeout),
		grpc.WithDialer(func(addr string, timeout time.Duration) (net.Conn, error) {
			return net.DialTimeout("unix", addr, timeout)
		}),
	)

	if err != nil {
		return nil, err
	}

	return c, nil
}
