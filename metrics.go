//go:build windows

package main

import (
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// ---------- RAM ----------

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func readRAM() (pct, usedGB, totalGB float64) {
	m := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if call(pGlobalMemoryStatusEx, uintptr(unsafe.Pointer(&m))) == 0 || m.TotalPhys == 0 {
		return 0, 0, 0
	}
	used := m.TotalPhys - m.AvailPhys
	const gb = 1 << 30
	return float64(used) * 100 / float64(m.TotalPhys), float64(used) / gb, float64(m.TotalPhys) / gb
}

// ---------- CPU + GPU via PDH (same counters Task Manager uses) ----------

const (
	pdhFmtDouble       = 0x00000200
	pdhMoreData        = 0x800007D2
	pdhCStatusValid    = 0
	pdhCStatusNewValid = 1
)

type pdhFmtValue struct {
	CStatus uint32
	_       uint32
	Double  float64
}

type pdhFmtItem struct {
	Name  *uint16
	Value pdhFmtValue
}

type GPUInfo struct {
	Name       string
	Util       float64
	Integrated bool
	Active     bool // some process holds a GPU context; false = idle/asleep (dGPU powered down)
	Merged     bool // a combined "GPU" entry (Look → Separate iGPU / dGPU off)
}

type gpuAdapter struct {
	luid       uint64
	name       string
	integrated bool
}

type Perf struct {
	query    uintptr
	cpu      uintptr
	gpu      uintptr
	buf      []byte
	adapters []gpuAdapter
	seen     map[uint64]bool
}

func newPerf() *Perf {
	p := &Perf{adapters: enumAdapters()}
	if call(pPdhOpenQueryW, 0, 0, uintptr(unsafe.Pointer(&p.query))) != 0 {
		p.query = 0
		return p
	}
	add := func(path string) uintptr {
		var c uintptr
		if call(pPdhAddEnglishCounterW, p.query, uintptr(unsafe.Pointer(u16(path))), 0, uintptr(unsafe.Pointer(&c))) != 0 {
			return 0
		}
		return c
	}
	// Current Windows 11 Task Manager uses the standard "% Processor Time"
	// metric (verified side by side on build 26300). "% Processor Utility"
	// (frequency-scaled, used by older Task Manager) reads ~30 points higher.
	p.cpu = add(`\Processor Information(_Total)\% Processor Time`)
	if p.cpu == 0 {
		p.cpu = add(`\Processor(_Total)\% Processor Time`)
	}
	p.gpu = add(`\GPU Engine(*)\Utilization Percentage`)
	call(pPdhCollectQueryData, p.query) // rate counters need a baseline sample
	return p
}

// collect samples CPU and per-adapter GPU utilization.
// ok is false until two samples exist.
func (p *Perf) collect() (cpu float64, cpuOK bool, gpus []GPUInfo, gpuOK bool) {
	if p.query == 0 {
		return
	}
	call(pPdhCollectQueryData, p.query)

	if p.cpu != 0 {
		var v pdhFmtValue
		if call(pPdhGetFormattedCounterValue, p.cpu, pdhFmtDouble, 0, uintptr(unsafe.Pointer(&v))) == 0 &&
			(v.CStatus == pdhCStatusValid || v.CStatus == pdhCStatusNewValid) {
			cpu, cpuOK = clamp(v.Double), true
		}
	}

	if p.gpu != 0 {
		gpus, gpuOK = p.collectGPU()
	}
	return
}

func (p *Perf) collectGPU() ([]GPUInfo, bool) {
	var bufSize, count uint32
	r := call(pPdhGetFormattedCounterArrayW, p.gpu, pdhFmtDouble,
		uintptr(unsafe.Pointer(&bufSize)), uintptr(unsafe.Pointer(&count)), 0)
	if uint32(r) != pdhMoreData || bufSize == 0 {
		return nil, false
	}
	if len(p.buf) < int(bufSize) {
		p.buf = make([]byte, bufSize+4096)
	}
	r = call(pPdhGetFormattedCounterArrayW, p.gpu, pdhFmtDouble,
		uintptr(unsafe.Pointer(&bufSize)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&p.buf[0])))
	if r != 0 || count == 0 {
		return nil, false
	}
	items := unsafe.Slice((*pdhFmtItem)(unsafe.Pointer(&p.buf[0])), count)

	// Instance names look like:
	//   pid_1234_luid_0x00000000_0x0000D3C5_phys_0_eng_3_engtype_3D
	// Task Manager: engine load = sum over processes; GPU load = busiest engine.
	engines := make(map[string]float64)
	valid := false
	for i := range items {
		it := &items[i]
		if it.Value.CStatus != pdhCStatusValid && it.Value.CStatus != pdhCStatusNewValid {
			continue
		}
		valid = true
		name := u16ptrToString(it.Name)
		start := strings.Index(name, "luid_")
		end := strings.Index(name, "_engtype_")
		if start < 0 || end < start {
			continue
		}
		engines[name[start:end]] += it.Value.Double
	}
	if !valid {
		return nil, false
	}

	perAdapter := make(map[uint64]float64)
	for key, v := range engines {
		luid, ok := parseLUID(key)
		if !ok {
			continue
		}
		if v > perAdapter[luid] {
			perAdapter[luid] = v
		}
	}

	// DXGI can list the same physical GPU twice (e.g. display-only LUIDs);
	// only show adapters that have ever reported engine counters.
	if p.seen == nil {
		p.seen = map[uint64]bool{}
	}
	for l := range perAdapter {
		p.seen[l] = true
	}

	var out []GPUInfo
	if len(p.adapters) > 0 {
		// A sleeping dGPU may report no engines yet, so keep adapters whose
		// name is unique; drop unseen duplicates of an already-listed name.
		seenName := map[string]bool{}
		for _, a := range p.adapters {
			if p.seen[a.luid] {
				seenName[a.name] = true
			}
		}
		listed := map[string]bool{}
		for _, a := range p.adapters {
			if p.seen[a.luid] || (!seenName[a.name] && !listed[a.name]) {
				listed[a.name] = true
				util, active := perAdapter[a.luid]
				out = append(out, GPUInfo{Name: a.name, Util: clamp(util), Integrated: a.integrated, Active: active})
			}
		}
	} else {
		// No DXGI names: list whatever adapters have engines.
		luids := make([]uint64, 0, len(perAdapter))
		for l := range perAdapter {
			luids = append(luids, l)
		}
		sort.Slice(luids, func(i, j int) bool { return luids[i] < luids[j] })
		for i, l := range luids {
			out = append(out, GPUInfo{Name: "GPU " + strconv.Itoa(i), Util: clamp(perAdapter[l]), Active: true})
		}
	}
	return out, true
}

// parseLUID parses "luid_0xHHHHHHHH_0xLLLLLLLL_..." into HighPart<<32 | LowPart.
func parseLUID(s string) (uint64, bool) {
	parts := strings.Split(s, "_")
	if len(parts) < 3 || parts[0] != "luid" {
		return 0, false
	}
	hi, err1 := strconv.ParseUint(strings.TrimPrefix(parts[1], "0x"), 16, 32)
	lo, err2 := strconv.ParseUint(strings.TrimPrefix(parts[2], "0x"), 16, 32)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return hi<<32 | lo, true
}

// ---------- GPU names via DXGI (no device is created, the dGPU is not woken) ----------

type comObj struct{ vtbl *[32]uintptr }

func (o *comObj) call(idx int, args ...uintptr) uintptr {
	a := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	r, _, _ := syscall.SyscallN(o.vtbl[idx], a...)
	return r
}

func (o *comObj) release() { o.call(2) }

type dxgiAdapterDesc1 struct {
	Description           [128]uint16
	VendorID              uint32
	DeviceID              uint32
	SubSysID              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	LuidLow               uint32
	LuidHigh              int32
	Flags                 uint32
}

func enumAdapters() []gpuAdapter {
	if modDxgi.Load() != nil {
		return nil
	}
	iid := guid{0x770aae78, 0xf26f, 0x4dba, [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	var factory *comObj
	if call(pCreateDXGIFactory1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&factory))) != 0 || factory == nil {
		return nil
	}
	defer factory.release()

	var out []gpuAdapter
	seen := map[uint64]bool{}
	for i := 0; i < 16; i++ {
		var adapter *comObj
		if factory.call(12, uintptr(i), uintptr(unsafe.Pointer(&adapter))) != 0 || adapter == nil { // EnumAdapters1
			break
		}
		var d dxgiAdapterDesc1
		hr := adapter.call(10, uintptr(unsafe.Pointer(&d))) // GetDesc1
		adapter.release()
		if hr != 0 {
			continue
		}
		name := syscall.UTF16ToString(d.Description[:])
		const software = 2
		if d.Flags&software != 0 || d.VendorID == 0x1414 || strings.Contains(strings.ToLower(name), "virtual") {
			continue // Microsoft Basic Render, Parsec/IDD virtual displays, etc.
		}
		luid := uint64(uint32(d.LuidHigh))<<32 | uint64(d.LuidLow)
		if seen[luid] {
			continue
		}
		seen[luid] = true
		// Integrated GPUs report little or no dedicated VRAM (Intel UHD: 128 MB).
		integrated := d.DedicatedVideoMemory < 512<<20
		out = append(out, gpuAdapter{luid: luid, name: shortGPUName(name), integrated: integrated})
	}
	return out
}

func shortGPUName(s string) string {
	for _, junk := range []string{"NVIDIA ", "GeForce ", "AMD ", "Radeon(TM) ", "Intel(R) ", "(R)", "(TM)", " Graphics", " GPU"} {
		s = strings.ReplaceAll(s, junk, "")
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "GPU"
	}
	return s
}

func clamp(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
