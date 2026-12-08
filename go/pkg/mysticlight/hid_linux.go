//go:build linux
// +build linux

package mysticlight

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

func hidiocsfeature(length uintptr) uintptr {
	return (3 << 30) | (length << 16) | (uintptr('H') << 8) | 0x06
}

func hidiocgfeature(length uintptr) uintptr {
	return (3 << 30) | (length << 16) | (uintptr('H') << 8) | 0x07
}

// DeviceInfo describes a discovered MSI Mystic Light (0db0:0076) hidraw device.
type DeviceInfo struct {
	Path   string // Linux device node path (e.g. "/dev/hidraw3")
	Name   string // HID_NAME reported by sysfs uevent
	Serial string // HID_UNIQ / USB serial string (often begins with board code like "7E81...")
	Phys   string // HID_PHYS USB topology path
}

// Discover scans /sys/class/hidraw for MSI Mystic Light (0db0:0076) controllers.
func Discover() ([]DeviceInfo, error) {
	matches, err := filepath.Glob("/sys/class/hidraw/hidraw*")
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)

	needle := fmt.Sprintf("%08X:%08X", VID, PID)
	var out []DeviceInfo
	for _, sysPath := range matches {
		ueventBytes, err := os.ReadFile(filepath.Join(sysPath, "device", "uevent"))
		if err != nil {
			continue
		}
		uevent := string(ueventBytes)
		if !strings.Contains(strings.ToUpper(uevent), needle) {
			continue
		}
		info := DeviceInfo{
			Path: "/dev/" + filepath.Base(sysPath),
			Name: "MSI MYSTIC LIGHT",
		}
		for _, line := range strings.Split(uevent, "\n") {
			if v, ok := strings.CutPrefix(line, "HID_NAME="); ok {
				info.Name = strings.TrimSpace(v)
			} else if v, ok := strings.CutPrefix(line, "HID_UNIQ="); ok {
				info.Serial = strings.TrimSpace(v)
			} else if v, ok := strings.CutPrefix(line, "HID_PHYS="); ok {
				info.Phys = strings.TrimSpace(v)
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// SelectDevice selects a device by numeric index or case-insensitive substring.
func SelectDevice(devices []DeviceInfo, selector string) (DeviceInfo, error) {
	if len(devices) == 0 {
		return DeviceInfo{}, errors.New("no MSI Mystic Light (0db0:0076) hidraw device found")
	}
	if selector == "" {
		return devices[0], nil
	}
	if idx, err := strconv.Atoi(selector); err == nil {
		if idx >= 0 && idx < len(devices) {
			return devices[idx], nil
		}
		return DeviceInfo{}, fmt.Errorf("device index %d out of range (found %d)", idx, len(devices))
	}
	needle := strings.ToLower(selector)
	for _, d := range devices {
		if strings.Contains(strings.ToLower(d.Name), needle) ||
			strings.Contains(strings.ToLower(d.Serial), needle) ||
			strings.Contains(strings.ToLower(d.Path), needle) {
			return d, nil
		}
	}
	return DeviceInfo{}, fmt.Errorf("no matching MSI Mystic Light device for %q", selector)
}

// Device represents an open handle to a /dev/hidraw* node.
type Device struct {
	Info DeviceInfo
	file *os.File
}

// Open opens a hidraw device for reading and writing.
func Open(info DeviceInfo) (*Device, error) {
	f, err := os.OpenFile(info.Path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return &Device{Info: info, file: f}, nil
}

// OpenReadOnly opens a hidraw device for read-only inspection.
func OpenReadOnly(info DeviceInfo) (*Device, error) {
	f, err := os.OpenFile(info.Path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	return &Device{Info: info, file: f}, nil
}

// Close closes the underlying /dev/hidraw* file descriptor.
// Calling Close multiple times is safe and returns nil after the first close.
func (d *Device) Close() error {
	if d.file == nil {
		return nil
	}
	err := d.file.Close()
	d.file = nil
	return err
}

// ReadReport50 reads the current 290-byte Feature Report 0x50 from the MCU
// via HIDIOCGFEATURE.
func (d *Device) ReadReport50() (*Report50, error) {
	r := NewReport50()
	n, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		d.file.Fd(),
		hidiocgfeature(ReportLenConfig),
		uintptr(unsafe.Pointer(&r.Raw[0])),
	)
	if errno != 0 {
		return nil, fmt.Errorf("HIDIOCGFEATURE(0x50): %w", errno)
	}
	if int(n) != ReportLenConfig {
		return nil, fmt.Errorf("expected %d bytes from Report 0x50, got %d", ReportLenConfig, n)
	}
	return r, nil
}

// WriteReport50 writes a 290-byte Feature Report 0x50 to the MCU via
// HIDIOCSFEATURE and returns the number of bytes reported by the ioctl.
// The Device must have been opened with [Open] (read-write).
func (d *Device) WriteReport50(r *Report50) (int, error) {
	if r == nil || r.Raw[0] != ReportIDConfig {
		return 0, errors.New("invalid Report 0x50 buffer")
	}
	n, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		d.file.Fd(),
		hidiocsfeature(ReportLenConfig),
		uintptr(unsafe.Pointer(&r.Raw[0])),
	)
	if errno != 0 {
		return 0, fmt.Errorf("HIDIOCSFEATURE(0x50): %w", errno)
	}
	return int(n), nil
}
