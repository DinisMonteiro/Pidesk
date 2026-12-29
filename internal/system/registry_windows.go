//go:build windows

package system

import "syscall"

func regOpen(path string) (syscall.Handle, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, p, 0, syscall.KEY_READ, &h); err != nil {
		return 0, err
	}
	return h, nil
}

func regEnumSubkeys(path string) []string {
	h, err := regOpen(path)
	if err != nil {
		return nil
	}
	defer syscall.RegCloseKey(h)

	var out []string
	for i := uint32(0); ; i++ {
		buf := make([]uint16, 256)
		size := uint32(len(buf))
		if err := syscall.RegEnumKeyEx(h, i, &buf[0], &size, nil, nil, nil, nil); err != nil {
			break
		}
		out = append(out, syscall.UTF16ToString(buf[:size]))
	}
	return out
}

func regReadRaw(path, value string) (uint32, []byte, bool) {
	h, err := regOpen(path)
	if err != nil {
		return 0, nil, false
	}
	defer syscall.RegCloseKey(h)

	name, err := syscall.UTF16PtrFromString(value)
	if err != nil {
		return 0, nil, false
	}
	var typ uint32
	var size uint32
	if err := syscall.RegQueryValueEx(h, name, nil, &typ, nil, &size); err != nil {
		return 0, nil, false
	}
	if size == 0 {
		return typ, nil, true
	}
	buf := make([]byte, size)
	if err := syscall.RegQueryValueEx(h, name, nil, &typ, &buf[0], &size); err != nil {
		return 0, nil, false
	}
	if int(size) > len(buf) {
		size = uint32(len(buf))
	}
	return typ, buf[:size], true
}

func bytesToUTF16(data []byte) []uint16 {
	n := len(data) / 2
	out := make([]uint16, n)
	for i := 0; i < n; i++ {
		out[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
	}
	return out
}

func regReadStrings(path, value string) []string {
	typ, data, ok := regReadRaw(path, value)
	if !ok {
		return nil
	}
	u := bytesToUTF16(data)
	switch typ {
	case syscall.REG_SZ, syscall.REG_EXPAND_SZ:
		if s := syscall.UTF16ToString(u); s != "" {
			return []string{s}
		}
	case syscall.REG_MULTI_SZ:
		var out []string
		start := 0
		for i := 0; i < len(u); i++ {
			if u[i] == 0 {
				if i > start {
					out = append(out, syscall.UTF16ToString(u[start:i]))
				}
				start = i + 1
			}
		}
		if start < len(u) {
			if s := syscall.UTF16ToString(u[start:]); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func regReadString(path, value string) string {
	list := regReadStrings(path, value)
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

func regReadDWord(path, value string) (uint32, bool) {
	typ, data, ok := regReadRaw(path, value)
	if !ok || typ != syscall.REG_DWORD || len(data) < 4 {
		return 0, false
	}
	return uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16 | uint32(data[3])<<24, true
}
