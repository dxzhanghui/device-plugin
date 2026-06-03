package common

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"log/slog"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
)

const aliasMetaPath = "/etc/orion/k8s-device-plugin/alias.json"

type AliasMeta struct {
	Alias   string   `json:"alias"`
	Gmem    []string `json:"gmem"`
	GmemNum []int64
}

var AliasRuleMap map[string]AliasMeta

// 定义结构体来映射 JSON 数据
type Device struct {
	DeviceName         string `json:"device_name"`
	DeviceMemory       int64  `json:"device_memory"`
	DeviceType         string `json:"device_type"`
	DeviceVendor       string `json:"device_vendor"`
	DeviceSpecificName string
	DeviceSize         int64
	DeviceSizeList     []int64
}

type ResponseData struct {
	ReportedList []Device `json:"reported_list"`
}

type APIResponse struct {
	Code int          `json:"code"`
	Data ResponseData `json:"data"`
}

func GetDeviceList(controllerAddr string) (deviceList []Device, err error) {

	deviceList, err = getDeviceList(controllerAddr)
	if err != nil {
		return
	}

	slog.Debug(fmt.Sprintf("init deviceList:%v", deviceList))
	deviceList = removeDuplicateDevice(deviceList)
	slog.Debug(fmt.Sprintf("de-duplicate deviceList:%v", deviceList))

	err = initAndValidAliasMeta()
	if err != nil {
		return
	}

	//获取每种设备对应的显卡规格，来和alias里面的内容做对比校验
	deviceNameToGmemMap := make(map[string][]int64)
	for _, device := range deviceList {
		deviceNameToGmemMap[device.DeviceName] = append(deviceNameToGmemMap[device.DeviceName], device.DeviceMemory)
	}

	for dName, list := range deviceNameToGmemMap {
		//每种设备在alias.json里面必须规定其类型和显卡规格
		meta, ok := AliasRuleMap[dName]
		if !ok {
			err = fmt.Errorf("device:%s has no alias info", dName)
			return
		}
		if len(list) > len(meta.GmemNum) {
			err = fmt.Errorf("device:%s has invalid alias info:%v", dName, meta)
			return
		}

		//实际显卡数值必定能在alias的显卡规格找到匹配值，如果实际显卡规格有多种的话要对其进行合理性判断
		sort.Slice(list, func(i, j int) bool { return list[i] < list[j] })
		var tmpMemList []int64
		for _, n := range list {
			found, g := GetGmemSize(n, meta.GmemNum)
			if !found {
				err = fmt.Errorf("alias gmem list:%v:%v don't match with cluster device gmem:%v", meta.Gmem, meta.GmemNum, list)
				return
			}
			tmpMemList = append(tmpMemList, g)
		}

		if len(tmpMemList) > 1 {
			for i := 0; i < len(tmpMemList)-1; i++ {
				if tmpMemList[i] >= tmpMemList[i+1] {
					err = fmt.Errorf("gmem list:%v:%v don't match with cluster device gmem:%v", meta.Gmem, meta.GmemNum, list)
					return
				}
			}
		}
	}

	//拼接资源名和显卡规格，得到其特有的resource name
	for i := range deviceList {
		deviceInfo := deviceList[i]
		deviceName := deviceInfo.DeviceName
		meta, ok := AliasRuleMap[deviceName]
		if !ok {
			err = fmt.Errorf("could not find alias for device:%s", deviceName)
			return
		}
		aliasStr := meta.Alias
		found, g := GetGmemSize(deviceList[i].DeviceMemory, meta.GmemNum)
		if !found {
			err = fmt.Errorf("can not find :%d in %v", deviceList[i].DeviceMemory, meta.GmemNum)
			return
		}
		tmpGmem := g / 1024
		tmpGmemStr := strconv.Itoa(int(tmpGmem))
		deviceInfo.DeviceSpecificName = aliasStr + "-" + tmpGmemStr + "g"
		deviceInfo.DeviceSize = g
		deviceInfo.DeviceSizeList = meta.GmemNum
		deviceList[i] = deviceInfo
	}

	return
}

// 根据显存列表找到大于实际显存规格的最大值
func GetGmemSize(gmem int64, gmemList []int64) (bool, int64) {
	sort.Slice(gmemList, func(i, j int) bool { return gmemList[i] < gmemList[j] })
	for _, n := range gmemList {
		if gmem <= n {
			return true, n
		}
	}

	return false, -1
}

func getDeviceList(controllerAddr string) ([]Device, error) {

	var deviceList = make([]Device, 0)

	/*
		从controller处拿到集群内所有卡设备种类列表
		从controller负责人处了解到同一种卡有多种显卡规格的话会返回多条记录
	*/
	// url := "http://orion-controller.orion:9123/v2/devices/devicenames?includeDeviceMemory=true"
	url := fmt.Sprintf("http://%s/v2/devices/devicenames?includeDeviceMemory=true", controllerAddr)
	slog.Debug(fmt.Sprintf("GetDeviceList get url:%s", url))
	resp, err := http.Get(url)
	if err != nil {
		return deviceList, err
	}
	defer resp.Body.Close()

	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return deviceList, err
	}

	var apiResponse APIResponse
	err = json.Unmarshal(body, &apiResponse)
	if err != nil {
		return deviceList, err
	}

	for _, device := range apiResponse.Data.ReportedList {
		device.DeviceName = strings.ReplaceAll(device.DeviceName, " ", "-")
		slog.Info(fmt.Sprintf("device_name:%s, device_memory: %dMiB, device_type:%s, device_vendor: %s",
			device.DeviceName, device.DeviceMemory, device.DeviceType, device.DeviceVendor))
	}
	deviceList = apiResponse.Data.ReportedList

	return deviceList, nil
}

func initAndValidAliasMeta() error {
	if len(AliasRuleMap) > 0 {
		return nil
	}

	AliasRuleMap = make(map[string]AliasMeta)

	//加载alias.json配置文件
	if _, err := os.Stat(aliasMetaPath); err != nil {
		slog.Error(fmt.Sprintf("Get aliasmeta file failed with err:%v", err))
		return err
	}

	byteConf, err := os.ReadFile(aliasMetaPath)
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to read file:%s", aliasMetaPath))
		return err
	}
	err = json.Unmarshal(byteConf, &AliasRuleMap)
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to unmarshal alias meta with path:%s error:%v", aliasMetaPath, err))
		return err
	}

	//验证alis.json内字段是不是符合规则，主要是显卡规格列表
	for dName, rule := range AliasRuleMap {
		//device name的alias内不能包含空格，开头和结尾不能有"-",不能为空
		aliasName := rule.Alias
		if aliasName == "" || strings.HasPrefix(aliasName, "-") || strings.HasSuffix(aliasName, "-") || strings.Contains(aliasName, " ") {
			return fmt.Errorf("device:%s has invalid alias:%s", dName, aliasName)
		}

		//检验显卡规格列表，必须是"Ng"格式，'N'表示数字
		for _, memStr := range rule.Gmem {
			if !strings.HasSuffix(memStr, "g") {
				return fmt.Errorf("device:%s has invalid gmem type:%s", dName, memStr)
			}

			s := strings.TrimSuffix(memStr, "g")
			gb, err := strconv.Atoi(s)
			if err != nil {

				slog.Error(fmt.Sprintf("Convert :%s failed with err:%v", s, err))
				return fmt.Errorf("device:%s has invalid gmem:%s", dName, memStr)
			}

			rule.GmemNum = append(rule.GmemNum, int64(gb)*1024)
		}
		AliasRuleMap[dName] = rule
	}

	slog.Debug(fmt.Sprintf("Parse alias.json:%s succeed and we get alias rule map:%v", aliasMetaPath, AliasRuleMap))
	return nil
}

// 根据controller返回的实际显存大小去推算显卡显存规格
func EstimateVRAM(actualMB int64, gmemList []int64) int64 {
	actualGB := float64(actualMB) / 1024

	defaultGmemList := []int64{4, 6, 8, 12, 16, 24, 32, 40, 48, 64, 80, 96}
	// 常见显存规格（单位 GB）
	if len(gmemList) == 0 {
		gmemList = defaultGmemList
		// for i, num := range gmemList {
		// 	gmemList[i] = num * 1024
		// }
	}
	slog.Debug(fmt.Sprintf("Get gmemList:%v", gmemList))
	// 遍历规格，找到最接近并大于等于实际显存的规格
	for _, size := range gmemList {
		if actualGB <= float64(size) {
			slog.Debug(fmt.Sprintf("find:%d in gmem list", size))
			return size
		}
	}

	//如果在meta的配置里面没找到对应值的话从常规显卡里面的值去找
	for _, size := range defaultGmemList {
		if actualGB <= float64(size) {
			slog.Warn(fmt.Sprintf("find:%d in default gmem list", size))
			return size
		}
	}

	// 如果没有匹配规格，返回最大规格
	slog.Warn(fmt.Sprintln("No size matched"))
	return gmemList[len(gmemList)-1]
}

// 如果集群内同一种规格的卡其实际显存占用不一样的话从controller处拿到的device列表有可能有多条
// 因此我们需要对其去重，去重条件是如果同一种卡其显存差不超过1G的话视为是同一种规格
// 如Tesla 4卡，显存为15305和显存为14998是同一种卡，只需要保留一条就行
func removeDuplicateDevice(list []Device) []Device {

	var retList = []Device{}
	// retList = list
	duplicateIndex := map[int]bool{}

	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			if list[i].DeviceName == list[j].DeviceName && math.Abs(float64(list[i].DeviceMemory-list[j].DeviceMemory)) < 1024 {
				duplicateIndex[j] = true
			}
		}
	}

	if len(duplicateIndex) > 0 {
		for i := 0; i < len(list); i++ {
			if ok := duplicateIndex[i]; !ok {
				retList = append(retList, list[i])
			}
		}
	} else {
		retList = list
	}

	return retList
}
