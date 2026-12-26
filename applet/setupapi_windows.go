package applet

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// setupDevice is a device that SetupAPI knows.
type setupDevice struct {
	set  windows.DevInfo
	info *windows.DevInfoData
}

// maxSetupDevices is the longest list of devices that hail reads.
const maxSetupDevices = 1 << 14

// setupDevices calls each with every device that is there and that the bus
// enumerator found, such as "PCI" or "USB".
func setupDevices(enumerator string, each func(setupDevice)) error {
	set, err := windows.SetupDiGetClassDevsEx(nil, enumerator, 0, windows.DIGCF_PRESENT|windows.DIGCF_ALLCLASSES, 0, "")
	if err != nil {
		return fmt.Errorf("SetupDiGetClassDevsEx: %w", err)
	}
	defer set.Close()
	for i := range maxSetupDevices {
		info, err := set.EnumDeviceInfo(i)
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("SetupDiEnumDeviceInfo: %w", err)
		}
		each(setupDevice{set, info})
	}
	return nil
}

// value returns the property prop, or nil when the device has none.
func (d setupDevice) value(prop windows.SPDRP) any {
	v, err := d.set.DeviceRegistryProperty(d.info, prop)
	if err != nil {
		return nil
	}
	return v
}

// text returns the text of the property prop, or "".
func (d setupDevice) text(prop windows.SPDRP) string {
	s, _ := d.value(prop).(string)
	return s
}

// number returns the number of the property prop, or 0.
func (d setupDevice) number(prop windows.SPDRP) uint32 {
	n, _ := d.value(prop).(uint32)
	return n
}

// names returns the names of the hardware, the most exact first.
func (d setupDevice) names() []string {
	list, _ := d.value(windows.SPDRP_HARDWAREID).([]string)
	return list
}
