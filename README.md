# k8s-device-plugin

A kubernetes device plugin for orion GPU resources.

## 作用

Kubernetes 支持使用自定义的硬件资源，但 k8s 为了能识别这种硬件资源，以及在调度层面能考虑到对应资源的使用情况，需要用户根据接口，提供 device-plugin 上报相关的信息。

我们的 k8s-device-plugin 正是上报 Orion GPU 相关资源数量及使用情况的组件。目前支持上报的资源包括：

| 资源名               | 功能            | 描述                                                        |
| :------------------- | :-------------- | :---------------------------------------------------------- |
| nvidia.com/gpu       | Nvidia GPU 数量 | 双资源池需要，意味着与 nvidia 官方的 device-plugin 无法共存 |
| virtaitech.com/gpu   | Orion GPU 数量  | 整个资源池(集群)最大可虚拟的卡数量                          |
| virtaitech.com/ratio | Orion GPU 算力  | 资源池算力，可关闭，默认为：物理卡数量 \* 100               |
| virtaitech.com/gmem  | Orion GPU 显存  | 资源池算力，可关闭，默认单位为: MiB                         |

## 部署

device-plugin 需要以 DaemonSet 的方式进行部署，以便在任意机器上上报正确的集群内可用 GPU 数量。

当前版本，能够自动识别本地 GPU，无需针对 `ORION_BIND_ADDR` 及相关的设定，做特殊处理。

```shell
$ kubectl apply -f deploy-plugin.yaml
```

## 配置

当前的版本，同时支持命令行参数和环境变量两种配置方式，在 k8s 中，建议直接使用环境变量的配置方式。
其中 `--nvidia-` 开头的参数，为 nvidia 官方 device-plugin 自带的参数，在此不做说明。

| 参数                                                       | 环境变量名                                   | 默认值                          | 说明                                        | 必要性 | 数值类型                                            | 版本                     |
| :--------------------------------------------------------- | :------------------------------------------- | :------------------------------ | :------------------------------------------ | :----- | :-------------------------------------------------- | :----------------------- |
| --controller value, --orion-controller value               | `ORION_CONTROLLER`                           | `'orionx-controller.orionx:9123'` | orion controller 的地址                     | 是     | 字符串，支持逗号分隔的高可用配置                    | `>=2.4.10`               |
| --data                                                     | `ORION_API_VERSION`                          | -                               | 指定 orion-controller 的 data 版本          | 是     | 字符串，`2.4`                                       | `>=2.4.10 && < v3.0.0`   |
| --p_name                                                   | `DEVICE_NAME`, `ORION_RES_P_NAME`            | `'nvidia.com/gpu'`              | 指定 NVIDIA 卡资源名                        | 否     | 字符串，符合 K8s 资源名规范的名称                   | `>=2.4.13.1 && < v3.0.0` |
| --v_name                                                   | `ORION_RES_NAME`，`ORION_RES_V_NAME`         | `'virtaitech.com/gpu'`          | 指定 vGPU  资源名                           | 是     | 字符串，符合 K8s 资源名规范的名称                   | `>=2.4.13.1 && < v3.0.0` |
| --v_ratio                                                  | `ORION_RES_RATIO`                            | `'virtaitech.com/ratio'`        | 指定 vGPU  资源名                           | 否     | 字符串，符合 K8s 资源名规范的名称                   | `>=2.4.13.1 && < v3.0.0` |
| --v_gmem                                                   | `ORION_RES_GMEM`                             | `'virtaitech.com/gmem'`         | 指定 vGPU  资源名                           | 否     | 字符串，符合 K8s 资源名规范的名称                   | `>=2.4.13.1 && < v3.0.0` |
| -                                                          | `NVIDIA_GPU_RESNAME`                         | `'nvidia.com/gpu'`              | nvidia 卡的资源名                           | 否     | 字符串，符合 K8s 资源名规范的名称                   | `>=3.0.0`                |
| -                                                          | `ORION_VGPU_RESNAME`                         | `'virtaitech.com/gpu'`          | Orion 虚拟 GPU 数量资源名                   | 是     | 字符串，符合 K8s 资源名规范的名称                   | `>=3.0.0`                |
| -                                                          | `ORION_RATIO_RESNAME`                        | `'virtaitech.com/ratio'`        | Orion 虚拟 GPU 算力资源名，置空以禁用       | 否     | 字符串，符合 K8s 资源名规范的名称                   | `>=3.0.0`                |
| -                                                          | `ORION_GMEM_RESNAME`                         | `'virtaitech.com/gmem'`         | Orion 虚拟 GPU 显存资源名，置空以禁用       | 否     | 字符串，符合 K8s 资源名规范的名称                   | `>=3.0.0`                |
| -                                                          | `ORION_HOST_IP`                              | -                               | 指定当前组件的 HostIP                       | 是     | 字符串，合法 IP 地址                                | `>=3.0.0`                | downwardAPI 引用 `status.hostIP` |
| --report_only_local_vgpu, --orion-local-vgpu               | `ORION_LOCAL_VGPU`, `REPORT_ONLY_LOCAL_VGPU` | `false`                         | 只上报本地的 Orion GPU 数量，而非整个资源量 | 否     | `boolean` 型，支持 `true` 和 `false`                | `>=2.4.13.1`             |
| --force_vgpu_number value, --orion-force-vgpu-number value | `ORION_FORCE_NUMBER`                         | `-1`                            | 强制上报该数量的 Orion GPU，数值 >=0 时生效 | 否     | `integer` 型                                        | `>=2.4.13.1`             |
| --mnt value, --orion-extra-mnt value                       | `ORION_MNT_PATH`                             | `'{}'`                          | 额外的 mount 路径                           | 否     | 压缩的 JSON 对象字符串（无换行），只支持 1 层键值对 | `>=2.4.13.1`             |
| --env value, --orion-extra-env value                       | `ORION_ENV`                                  | `'{}'`                          | 额外的环境变量                              | 否     | 压缩的 JSON 对象字符串（无换行），只支持 1 层键值对 | `>=2.4.13.1`             |
| -                                                          | `MY_NODE_NAME`                               | -                               | 指定当前节点名                              | 否     | 直接使用 downwardAPI 引用 `spec.nodeName`           | `>=3.1.4`                |
| --orion_extend_native_resource    | `ORION_EXTEND_NATIVE_RESOURCE`  | `false`   |    物理卡是否上报卡型号 | 否  | `boolean`型，支持`true`和`false` | `>3.6.0` |
| --orion_extend_orion_resource    | `ORION_EXTEND_ORION_RESOURCE`  | `false`   |    虚拟卡卡是否上报卡型号 | 否  | `boolean`型，支持`true`和`false` | `>3.6.0` |


```shell
% ./k8s-device-plugin -h
NAME:
   k8s-device-plugin - A new cli application

USAGE:
   k8s-device-plugin [global options] command [command options] [arguments...]

VERSION:
   v3.0.0

COMMANDS:
   help, h  Shows a list of commands or help for one command

GLOBAL OPTIONS:
   --nvidia-fail-on-init-error                                 fail the plugin if an error is encountered during initialization, otherwise block indefinitely (default: false) [$FAIL_ON_INIT_ERROR]
   --nvidia-pass-device-specs                                  pass the list of DeviceSpecs to the kubelet on Allocate() (default: false) [$PASS_DEVICE_SPECS]
   --nvidia-device-list-strategy value                         the desired strategy for passing the device list to the underlying runtime:
                                                                 [envvar | volume-mounts] (default: "envvar") [$DEVICE_LIST_STRATEGY]
   --nvidia-device-id-strategy value                           the desired strategy for passing device IDs to the underlying runtime:
                                                                 [uuid | index] (default: "uuid") [$DEVICE_ID_STRATEGY]
   --nvidia-nvidia-driver-root value                           the root path for the NVIDIA driver installation (typical values are '/' or '/run/nvidia/driver') (default: "/") [$NVIDIA_DRIVER_ROOT]
   --controller value, --orion-controller value                the orion controller address (default: "orion-controller.orion:9123") [$ORION_CONTROLLER]
   --report_only_local_vgpu, --orion-local-vgpu                report only local vGPU count (default: false) [$ORION_LOCAL_VGPU, $REPORT_ONLY_LOCAL_VGPU]
   --force_vgpu_number value, --orion-force-vgpu-number value  force report the vGPU count (default: -1) [$ORION_FORCE_NUMBER]
   --mnt value, --orion-extra-mnt value                        the orion extra mount path (default: "{}") [$ORION_MNT_PATH]
   --env value, --orion-extra-env value                        the orion extra environment (default: "{}") [$ORION_ENV]
   --help, -h                                                  show help (default: false)
   --version, -v                                               print the version (default: false)
```
