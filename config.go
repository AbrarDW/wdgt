//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

const (
	trayCPU = iota
	trayGPU
	trayRAM
	trayBAT
	trayDGPU // added later: kept last so older config files still line up
	trayCount
)

type Config struct {
	X, Y           int32
	HasPos         bool
	ShowBar        bool
	Opacity        int // percent
	Locked         bool
	ClickThrough   bool
	Tray           [trayCount]bool
	TrayDGPUSet    bool // false in configs written before the dGPU icon existed
	IntervalMs     int
	Style          string // see styleNames
	SizePct        int    // 85, 100, 125, 150
	NoBackground   bool
	NoHistory      bool    // hide sparklines / history charts
	MergeGPU       bool    // show one combined GPU instead of iGPU + dGPU
	PanelClosed    bool    // Panel style collapsed to numbers only
	SideLeft       bool    // Side tab docked to the left edge
	SideY          float64 // Side tab position along the edge, 0 = top .. 1 = bottom
	NoClickTaskMgr bool    // clicking the widget does NOT open Task Manager
}

func defaultConfig() Config {
	return Config{ShowBar: true, Opacity: 90, Tray: [trayCount]bool{true, true, true, true, true}, TrayDGPUSet: true, IntervalMs: 500, Style: styleCapsule, SizePct: 100, SideY: 0.3}
}

func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "wdgt", "config.json")
}

func loadConfig() Config {
	c := defaultConfig()
	if p := configPath(); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) // tolerate a UTF-8 BOM (e.g. hand-edited in PowerShell)
			_ = json.Unmarshal(data, &c)
		}
	}
	if !c.TrayDGPUSet { // old config: dGPU icon follows the old GPU icon setting
		c.Tray[trayDGPU] = c.Tray[trayGPU]
		c.TrayDGPUSet = true
	}
	if c.Opacity < 30 || c.Opacity > 100 {
		c.Opacity = 90
	}
	if !validStyle(c.Style) {
		c.Style = styleCapsule
	}
	c.SideY = min(max(c.SideY, 0), 1)
	if c.SizePct < 50 || c.SizePct > 300 {
		c.SizePct = 100
	}
	if c.IntervalMs < 100 || c.IntervalMs > 5000 {
		c.IntervalMs = 500
	}
	return c
}

func (c *Config) save() {
	p := configPath()
	if p == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	data, _ := json.MarshalIndent(c, "", "  ")
	_ = os.WriteFile(p, data, 0o644)
}

// ---------- Start with Windows (HKCU\...\Run) ----------

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const runValue = "wdgt"

func openRunKey(access uint32) (syscall.Handle, bool) {
	var k syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, u16(runKey), 0, access, &k) != nil {
		return 0, false
	}
	return k, true
}

func autostartEnabled() bool {
	k, ok := openRunKey(syscall.KEY_QUERY_VALUE)
	if !ok {
		return false
	}
	defer syscall.RegCloseKey(k)
	var typ, n uint32
	return syscall.RegQueryValueEx(k, u16(runValue), nil, &typ, nil, &n) == nil
}

func setAutostart(on bool) {
	k, ok := openRunKey(syscall.KEY_SET_VALUE)
	if !ok {
		return
	}
	defer syscall.RegCloseKey(k)
	if !on {
		call(pRegDeleteValueW, uintptr(k), uintptr(unsafe.Pointer(u16(runValue))))
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	val, _ := syscall.UTF16FromString(`"` + exe + `"`)
	call(pRegSetValueExW, uintptr(k), uintptr(unsafe.Pointer(u16(runValue))), 0, syscall.REG_SZ,
		uintptr(unsafe.Pointer(&val[0])), uintptr(len(val)*2))
}
