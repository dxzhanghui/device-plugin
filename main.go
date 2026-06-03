/*
 * Copyright (c) 2019-2021, NVIDIA CORPORATION.  All rights reserved.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	_ "net/http/pprof"
	"os"
	"strconv"
	"strings"
	"syscall"

	"gitlab.yellow.virtaitech.com/virtaitech/k8s-device-plugin/common"
	"gitlab.yellow.virtaitech.com/virtaitech/k8s-device-plugin/natives"

	"github.com/fsnotify/fsnotify"
	"github.com/urfave/cli/v2"
	"gitlab.yellow.virtaitech.com/orion-k8s-integration/orionctl/v3"
	"gitlab.yellow.virtaitech.com/orion-k8s-integration/orionctl/v3/api"
	pluginapi "k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1"
)

var version string = "v3.2.0" // This should be set at build time to indicate the actual version

var ( // MODIFIED: Add any flags you need here
	date   string
	branch string
	commit string

	orionControllerFlag          string
	orionGmemUnit                uint
	orionOnlyLocalvGPUFlag       bool
	orion_extend_native_resource bool
	orion_extend_orion_resource  bool
	orionForceNumberFlag         int
	orionEnvFlag                 string
	orionMntFlag                 string
	orionToken                   string
)

const deviceMetaPath = "/etc/orion/k8s-device-plugin/device.json"

func main() {
	c := cli.NewApp()
	c.Version = fmt.Sprintf("%s\n   date: %s\n   branch: %s\n   commit: %s)", version, date, branch, commit)
	c.Before = validateFlags
	c.Action = start

	c.Flags = []cli.Flag{}
	{ // MODIFIED: Add flags for orion device plugin
		if err := common.SetLogger(); err != nil {
			fmt.Printf("set logger error: %s", err)
			os.Exit(1)
		}

		// add nvidia prefix to nvidia flags
		for _, flag := range c.Flags {
			switch flagVal := flag.(type) {
			case *cli.StringFlag:
				flagVal.Name = "nvidia-" + flagVal.Name
			case *cli.BoolFlag:
				// deal with remote vGPU node
				if flagVal.Name == "fail-on-init-error" {
					flagVal.Value = false
				}
				flagVal.Name = "nvidia-" + flagVal.Name
			}
		}

		// add orion flags
		c.Flags = append(c.Flags, []cli.Flag{
			&cli.StringFlag{
				Name:        "controller",
				Aliases:     []string{"orion-controller"},
				Usage:       "the orion controller address",
				Value:       "orionx-controller.orionx:9123",
				Destination: &orionControllerFlag,
				EnvVars:     []string{"ORION_CONTROLLER"},
			},
			&cli.UintFlag{
				Name:        "memory_unit",
				Usage:       "Orion GPU memory size (MB) per resource",
				Value:       1,
				Destination: &orionGmemUnit,
				EnvVars:     []string{"ORION_GMEM_UNIT"},
			},
			&cli.BoolFlag{
				Name:        "report_only_local_vgpu",
				Aliases:     []string{"orion-local-vgpu"},
				Usage:       "report only local vGPU count",
				Value:       false,
				Destination: &orionOnlyLocalvGPUFlag,
				EnvVars:     []string{"ORION_LOCAL_VGPU", "REPORT_ONLY_LOCAL_VGPU"},
			},
			&cli.IntFlag{
				Name:        "force_vgpu_number",
				Aliases:     []string{"orion-force-vgpu-number"},
				Usage:       "force report the vGPU count",
				Value:       -1,
				Destination: &orionForceNumberFlag,
				EnvVars:     []string{"ORION_FORCE_NUMBER"},
			},
			&cli.StringFlag{
				Name:        "mnt",
				Aliases:     []string{"orion-extra-mnt"},
				Usage:       "the orion extra mount path",
				Value:       "{}",
				Destination: &orionMntFlag,
				EnvVars:     []string{"ORION_MNT_PATH"},
			},
			&cli.StringFlag{
				Name:        "env",
				Aliases:     []string{"orion-extra-env"},
				Usage:       "the orion extra environment",
				Value:       "{}",
				Destination: &orionEnvFlag,
				EnvVars:     []string{"ORION_ENV"},
			},
			&cli.StringFlag{
				Name:        "orion-token",
				Aliases:     []string{"token"},
				Usage:       "token for calling orion-controller",
				Value:       "",
				Destination: &orionToken,
				EnvVars:     []string{"ORION_CONTROLLER_TOKEN"},
			},
			&cli.StringFlag{
				Name:        "uname",
				Aliases:     []string{"opt_uname"},
				Usage:       "user name",
				Value:       "ORION",
				Destination: &common.UserName,
				EnvVars:     []string{common.UserNameEnvName},
			},
			&cli.BoolFlag{
				Name:        "orion_extend_native_resource",
				Usage:       "report the specific model of the physical card if it's true",
				Value:       false,
				Destination: &orion_extend_native_resource,
				EnvVars:     []string{"ORION_EXTEND_NATIVE_RESOURCE"},
			},
			&cli.BoolFlag{
				Name:        "orion_extend_orion_resource",
				Usage:       "report the specific model of the physical card if it's true",
				Value:       false,
				Destination: &orion_extend_orion_resource,
				EnvVars:     []string{"ORION_EXTEND_ORION_RESOURCE"},
			},
		}...)
	}

	err := c.Run(os.Args)
	if err != nil {
		slog.Error("Running", "error", err)
		os.Exit(1)
	}
}

func validateFlags(c *cli.Context) error {
	return nil
}

func initDeviceMeta() {

	if len(common.DeviceMetaConf) > 0 {
		return
	}
	defaultDeviceMeta := []common.DeviceMeta{
		{
			DeviceType:  "GPU",
			NativeCount: "nvidia.com/gpu",
			OrionXCount: common.VirtaitechReplace("virtaitech.com/gpu"),
			OrionXMem:   common.VirtaitechReplace("virtaitech.com/gmem"),
			OrionXRatio: common.VirtaitechReplace("virtaitech.com/ratio"),
			GmemUnit:    1024,
			RatioUnit:   1,
		},
	}

	//
	if _, err := os.Stat(deviceMetaPath); err != nil {
		slog.Error(fmt.Sprintf("Get devicemeta file err： %v", err))
		common.DeviceMetaConf = defaultDeviceMeta
		return
	}
	byteConf, err := os.ReadFile(deviceMetaPath) // filename is the JSON file to read
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to read device meta path： %v ", err))
		os.Exit(1)
	}
	err = json.Unmarshal(byteConf, &common.DeviceMetaConf)
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to unmarshal device meta path： %v ", err))
		os.Exit(1)
	}
	if !validDeviceMeta() {
		slog.Error(fmt.Sprintf("Failed to validate device meta path： %v ", err))
		os.Exit(1)
	}

	// init mig info
	common.IsMigConfigured = false
	for _, meta := range common.DeviceMetaConf {
		if meta.DeviceType == "GPU" && strings.HasPrefix(meta.NativeCount, "nvidia.com/mig-") {
			common.IsMigConfigured = true
			break
		}
	}
}

func validDeviceMeta() bool {
	if len(common.DeviceMetaConf) == 0 {
		return false
	}
	for _, meta := range common.DeviceMetaConf {
		if meta.DeviceType == "" {
			slog.Error("Failed to validate device meta,device type is not specified")
			return false
		}
		if meta.OrionXMem != "" && meta.GmemUnit == 0 {
			slog.Error("Failed to validate device meta,gmem is specified but gmem unit is not specified")
			return false
		}
	}
	return true
}

func start(c *cli.Context) error {
	if val, ok := os.LookupEnv("DEBUG"); ok {
		if debug, _ := strconv.ParseBool(val); debug {
			go func() {
				fmt.Println("starting web server on :6060")
				fmt.Println(http.ListenAndServe(":6060", nil))
			}()
		}
	}

	{ // MODIFIED: initialize orion client
		_ = orionctl.InitControllerAddr(orionControllerFlag, orionToken, &api.OrionXServiceDto{
			HostIP:            os.Getenv("ORION_HOST_IP"),
			ServiceName:       "orionx_k8s_device_plugin",
			ServerIndependent: true,
			Singleton:         false,
			Components: []*api.OrionXServiceComponentDto{{
				Name:    "orionx_k8s_device_plugin",
				Version: version,
			}},
		})

		slog.Info(fmt.Sprintf("Subscribing from orion controller: %s,orionToken:%s", orionctl.OrionAddr, orionToken))
		if err := orionctl.InitServerSubscriber(); err != nil {
			slog.Error(fmt.Sprintf("Subscribe from orion controller error: %v", err))
			return fmt.Errorf("failed to initialize orion controller: %v", err)
		}
	}
	slog.Info("Parsing device Meta")
	initDeviceMeta()

	//init alias device list info
	slog.Info(fmt.Sprintf("get orion_extend_native_resource:%v orion_extend_orion_resource:%v", orion_extend_native_resource, orion_extend_orion_resource))
	var deviceList = make([]common.Device, 0)
	if orion_extend_native_resource || orion_extend_orion_resource {
		list, listErr := common.GetDeviceList(orionControllerFlag)
		slog.Info(fmt.Sprintf("get deviceList:%v", list))
		if listErr != nil {
			return fmt.Errorf("failed to get device list with error:%v", listErr)
		}

		deviceList = list
	}
	slog.Debug(fmt.Sprintf("get deviceList:%v", deviceList))

	slog.Info("Starting FS watcher.")
	watcher, err := newFSWatcher(pluginapi.DevicePluginPath)
	if err != nil {
		return fmt.Errorf("failed to create FS watcher: %v", err)
	}
	defer watcher.Close()

	slog.Info("Starting OS watcher.")
	sigs := newOSWatcher(syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)

	var ( // MODIFIED: add orion plugins declaration
		orionPlugins []common.OrionPlugin
	)
restart:

	slog.Info("Retreiving plugins.")
	started := 0
	pluginStartError := make(chan struct{})

	{ // MODIFIED: init orion device plugins
		for _, p := range orionPlugins {
			p.Stop()
		}

		// clean all already exists orion plugins
		orionPlugins = orionPlugins[:0]
		slog.Info(fmt.Sprintf("current device meta conf:%v", common.DeviceMetaConf))
		for _, meta := range common.DeviceMetaConf {
			if meta.OrionXCount != "" {
				if orion_extend_orion_resource {
					for _, d := range deviceList {
						if meta.DeviceType == d.DeviceType {
							orionPlugins = append(orionPlugins, NewOrionCountPlugin(meta, orionControllerFlag, orionMntFlag, orionEnvFlag, &d, orion_extend_orion_resource))
						}
					}
				} else {
					orionPlugins = append(orionPlugins, NewOrionCountPlugin(meta,
						orionControllerFlag, orionMntFlag, orionEnvFlag, nil, false))
				}
			}

			if meta.OrionXRatio != "" {
				if orion_extend_orion_resource {
					for _, d := range deviceList {
						if meta.DeviceType == d.DeviceType {
							orionPlugins = append(orionPlugins, NewOrionRatioPlugin(meta, &d, orion_extend_orion_resource))
						}
					}
				} else {
					orionPlugins = append(orionPlugins, NewOrionRatioPlugin(meta, nil, false))
				}
			}

			if meta.OrionXMem != "" {
				if orion_extend_orion_resource {
					for _, d := range deviceList {
						if meta.DeviceType == d.DeviceType {
							orionPlugins = append(orionPlugins, NewOrionMemoryPlugin(meta, &d, orion_extend_orion_resource))
						}
					}
				} else {
					orionPlugins = append(orionPlugins, NewOrionMemoryPlugin(meta, nil, false))
				}
			}

			if meta.NativeCount != "" {
				if orion_extend_native_resource {
					for _, d := range deviceList {
						if meta.DeviceType == d.DeviceType {
							orionPlugins = append(orionPlugins, natives.NewNativeCountPlugin(meta, &d, orion_extend_native_resource))
						}
					}
				} else {
					orionPlugins = append(orionPlugins, natives.NewNativeCountPlugin(meta, nil, false))
				}
			}
		}

		if orionOnlyLocalvGPUFlag {
			if orionctl.MyNodeName == "" {
				slog.Error("Failed to get current node: node name must be specified")
				os.Exit(1)
			}
		}

		for _, p := range orionPlugins {
			if err := p.Start(); err != nil {
				slog.Error(fmt.Sprintf("start plugin failed with error:%v", err))
				slog.Error("Could not contact Kubelet, retrying. Did you enable the device plugin feature gate?")
				slog.Error("You can check the prerequisites at: https://github.com/NVIDIA/k8s-device-plugin#prerequisites")
				slog.Error("You can learn how to set the runtime at: https://github.com/NVIDIA/k8s-device-plugin#quick-start")
				close(pluginStartError)
				goto events
			}
			started++
		}
	}

	if started == 0 {
		slog.Warn("No devices found. Waiting indefinitely.")
	} else { // MODIFIED: log the number of started plugins
		slog.Info(fmt.Sprintf("Started %d plugins, orion: %d", started, len(orionPlugins)))
	}

events:
	// Start an infinite loop, waiting for several indicators to either log
	// some messages, trigger a restart of the plugins, or exit the program.
	for {
		select {
		// If there was an error starting any plugins, restart them all.
		case <-pluginStartError:
			goto restart

		// Detect a kubelet restart by watching for a newly created
		// 'pluginapi.KubeletSocket' file. When this occurs, restart this loop,
		// restarting all of the plugins in the process.
		case event := <-watcher.Events:
			if event.Name == pluginapi.KubeletSocket && event.Op&fsnotify.Create == fsnotify.Create {
				slog.Info(fmt.Sprintf("inotify: %s created, restarting.", pluginapi.KubeletSocket))
				goto restart
			}

		// Watch for any other fs errors and log them.
		case err := <-watcher.Errors:
			slog.Info(fmt.Sprintf("inotify: %s", err))

		// Watch for any signals from the OS. On SIGHUP, restart this loop,
		// restarting all of the plugins in the process. On all other
		// signals, exit the loop and exit the program.
		case s := <-sigs:
			switch s {
			case syscall.SIGHUP:
				slog.Info("Received SIGHUP, restarting.")
				goto restart
			default:
				slog.Info(fmt.Sprintf("Received signal \"%v\", shutting down.", s))
				{ // MODIFIED: stop orion device plugins
					for _, p := range orionPlugins {
						p.Stop()
					}
				}
				break events
			}
		}
	}
	return nil
}
