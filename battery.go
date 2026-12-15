//go:build windows

package main

import (
	"math"
	"syscall"
	"time"
	"unsafe"
)

// Battery data comes straight from the battery class driver
// (IOCTL_BATTERY_QUERY_*), the same source as root\wmi BatteryStatus,
// without the weight of WMI/COM.

const (
	ioctlBatteryQueryTag         = 0x294040
	ioctlBatteryQueryInformation = 0x294044
	ioctlBatteryQueryStatus      = 0x29404C

	batteryPowerOnLine   = 0x1
	batteryDischarging   = 0x2
	batteryCharging      = 0x4
	batteryCapRelative   = 0x40000000
	batteryUnknownRate   = int32(-0x80000000)
	batteryUnknownCap    = 0xFFFFFFFF
	digcfPresent         = 0x2
	digcfDeviceInterface = 0x10
)

var guidDeviceBattery = guid{0x72631e54, 0x78a4, 0x11d0, [8]byte{0xbc, 0xf7, 0x00, 0xaa, 0x00, 0xb7, 0xb3, 0x2a}}

type spDeviceInterfaceData struct {
	CbSize   uint32
	Class    guid
	Flags    uint32
	Reserved uintptr
}

type batteryQueryInformation struct {
	Tag    uint32
	Level  int32
	AtRate int32
}

type batteryInformation struct {
	Capabilities     uint32
	Technology       uint8
	Reserved         [3]uint8
	Chemistry        [4]uint8
	DesignedCapacity uint32
	FullChargedCap   uint32
	DefaultAlert1    uint32
	DefaultAlert2    uint32
	CriticalBias     uint32
	CycleCount       uint32
}

type batteryWaitStatus struct {
	Tag          uint32
	Timeout      uint32
	PowerState   uint32
	LowCapacity  uint32
	HighCapacity uint32
}

type batteryStatus struct {
	PowerState uint32
	Capacity   uint32
	Voltage    uint32
	Rate       int32
}

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

type BatteryInfo struct {
	Present     bool
	Percent     float64
	OnAC        bool
	Charging    bool
	Discharging bool
	RateKnown   bool
	RateW       float64 // + charging, - discharging
	CapWh       float64
	FullWh      float64
	Voltage     float64
	Minutes     int // time to full / empty, -1 if unknown
}

type batteryDev struct {
	h        syscall.Handle
	tag      uint32
	full     uint32
	relative bool
}

type Battery struct {
	devs     []batteryDev
	lastOpen time.Time
	emaRate  float64 // smoothed rate (W) used for the time estimate
}

func (b *Battery) close() {
	for _, d := range b.devs {
		syscall.CloseHandle(d.h)
	}
	b.devs = nil
}

func (b *Battery) open() {
	b.close()
	b.lastOpen = time.Now()
	hdev := call(pSetupDiGetClassDevsW, uintptr(unsafe.Pointer(&guidDeviceBattery)), 0, 0, digcfPresent|digcfDeviceInterface)
	if hdev == 0 || hdev == ^uintptr(0) {
		return
	}
	defer call(pSetupDiDestroyDeviceInfoList, hdev)

	for i := 0; i < 8; i++ {
		did := spDeviceInterfaceData{CbSize: uint32(unsafe.Sizeof(spDeviceInterfaceData{}))}
		if call(pSetupDiEnumDeviceInterfaces, hdev, 0, uintptr(unsafe.Pointer(&guidDeviceBattery)), uintptr(i), uintptr(unsafe.Pointer(&did))) == 0 {
			break
		}
		var need uint32
		call(pSetupDiGetDeviceInterfaceDetailW, hdev, uintptr(unsafe.Pointer(&did)), 0, 0, uintptr(unsafe.Pointer(&need)), 0)
		if need < 8 {
			continue
		}
		buf := make([]byte, need+8)
		*(*uint32)(unsafe.Pointer(&buf[0])) = 8 // sizeof(SP_DEVICE_INTERFACE_DETAIL_DATA_W) on x64
		if call(pSetupDiGetDeviceInterfaceDetailW, hdev, uintptr(unsafe.Pointer(&did)), uintptr(unsafe.Pointer(&buf[0])), uintptr(need), 0, 0) == 0 {
			continue
		}
		path := (*uint16)(unsafe.Pointer(&buf[4]))
		h, err := syscall.CreateFile(path, syscall.GENERIC_READ|syscall.GENERIC_WRITE,
			syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			continue
		}
		d := batteryDev{h: h}
		if !b.queryTag(&d) || !b.queryInfo(&d) {
			syscall.CloseHandle(h)
			continue
		}
		b.devs = append(b.devs, d)
	}
}

func (b *Battery) queryTag(d *batteryDev) bool {
	var wait, tag, ret uint32
	err := syscall.DeviceIoControl(d.h, ioctlBatteryQueryTag,
		(*byte)(unsafe.Pointer(&wait)), 4, (*byte)(unsafe.Pointer(&tag)), 4, &ret, nil)
	if err != nil || tag == 0 {
		return false
	}
	d.tag = tag
	return true
}

func (b *Battery) queryInfo(d *batteryDev) bool {
	q := batteryQueryInformation{Tag: d.tag}
	var bi batteryInformation
	var ret uint32
	err := syscall.DeviceIoControl(d.h, ioctlBatteryQueryInformation,
		(*byte)(unsafe.Pointer(&q)), uint32(unsafe.Sizeof(q)),
		(*byte)(unsafe.Pointer(&bi)), uint32(unsafe.Sizeof(bi)), &ret, nil)
	if err != nil {
		return false
	}
	d.full = bi.FullChargedCap
	d.relative = bi.Capabilities&batteryCapRelative != 0
	return true
}

func (b *Battery) read() BatteryInfo {
	info := BatteryInfo{Minutes: -1}

	var sps systemPowerStatus
	haveSPS := call(pGetSystemPowerStatus, uintptr(unsafe.Pointer(&sps))) != 0
	if haveSPS {
		info.OnAC = sps.ACLineStatus == 1
		if sps.BatteryFlag&128 != 0 { // no system battery
			return info
		}
	}

	if len(b.devs) == 0 && time.Since(b.lastOpen) > 30*time.Second {
		b.open()
	}

	var capSum, fullSum uint64
	var rateSum int64
	var voltage uint32
	rateKnown, relative, ok := true, false, false
	for i := range b.devs {
		d := &b.devs[i]
		ws := batteryWaitStatus{Tag: d.tag}
		var st batteryStatus
		var ret uint32
		err := syscall.DeviceIoControl(d.h, ioctlBatteryQueryStatus,
			(*byte)(unsafe.Pointer(&ws)), uint32(unsafe.Sizeof(ws)),
			(*byte)(unsafe.Pointer(&st)), uint32(unsafe.Sizeof(st)), &ret, nil)
		if err != nil {
			b.close() // tag changed (battery swapped) or device gone: reopen soon
			b.lastOpen = time.Time{}
			ok = false
			break
		}
		ok = true
		if st.PowerState&batteryPowerOnLine != 0 {
			info.OnAC = true
		}
		if st.PowerState&batteryCharging != 0 {
			info.Charging = true
		}
		if st.PowerState&batteryDischarging != 0 {
			info.Discharging = true
		}
		if d.relative {
			relative = true
		}
		if st.Capacity != batteryUnknownCap {
			capSum += uint64(st.Capacity)
		}
		fullSum += uint64(d.full)
		if st.Rate == batteryUnknownRate {
			rateKnown = false
		} else {
			rateSum += int64(st.Rate)
		}
		if st.Voltage != batteryUnknownCap && st.Voltage > voltage {
			voltage = st.Voltage
		}
	}

	if !ok || fullSum == 0 {
		if haveSPS && sps.BatteryLifePercent <= 100 {
			info.Present = true
			info.Percent = float64(sps.BatteryLifePercent)
			info.Charging = sps.BatteryFlag&8 != 0
			info.Discharging = !info.OnAC
			if sps.BatteryLifeTime != 0xFFFFFFFF {
				info.Minutes = int(sps.BatteryLifeTime / 60)
			}
		}
		return info
	}

	info.Present = true
	info.Percent = math.Min(100, float64(capSum)*100/float64(fullSum))
	if relative {
		return info // capacities are percentages, rate is meaningless
	}
	info.CapWh = float64(capSum) / 1000
	info.FullWh = float64(fullSum) / 1000
	info.Voltage = float64(voltage) / 1000
	if rateKnown {
		info.RateKnown = true
		info.RateW = float64(rateSum) / 1000
	}

	// Smooth the rate for a stable time estimate; reset on direction change.
	if !info.RateKnown || info.RateW == 0 {
		b.emaRate = 0
		return info
	}
	if b.emaRate == 0 || (b.emaRate > 0) != (info.RateW > 0) {
		b.emaRate = info.RateW
	} else {
		b.emaRate += 0.25 * (info.RateW - b.emaRate)
	}
	var hours float64
	if b.emaRate > 0 {
		if info.Percent < 99.5 {
			hours = (info.FullWh - info.CapWh) / b.emaRate
		}
	} else {
		hours = info.CapWh / -b.emaRate
	}
	if hours > 0 && hours < 100 {
		info.Minutes = int(hours*60 + 0.5)
	}
	return info
}
