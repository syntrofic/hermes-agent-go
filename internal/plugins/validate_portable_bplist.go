package plugins

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"
)

var (
	plistShortVersionRE = regexp.MustCompile(`(?s)<key>CFBundleShortVersionString</key>\s*<string>([^<]*)</string>`)
	plistBundleVersionRE = regexp.MustCompile(`(?s)<key>CFBundleVersion</key>\s*<string>([^<]*)</string>`)
)

// readPlistVersion is official _plist_version: XML or binary Info.plist.
func readPlistVersion(bundle string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(bundle, "Contents", "Info.plist"))
	if err != nil {
		return "", false
	}
	if len(data) >= 8 && string(data[:8]) == "bplist00" {
		return bplistFlatStringDictKeys(data, []string{"CFBundleShortVersionString", "CFBundleVersion"})
	}
	for _, re := range []*regexp.Regexp{plistShortVersionRE, plistBundleVersionRE} {
		m := re.FindStringSubmatch(string(data))
		if len(m) == 2 && strings.TrimSpace(m[1]) != "" {
			return strings.TrimSpace(m[1]), true
		}
	}
	return "", false
}

// bplistFlatStringDictKeys reads preferred keys from a flat string→string top dict (Info.plist subset).
func bplistFlatStringDictKeys(data []byte, prefer []string) (string, bool) {
	dict, err := parseBplistStringDict(data)
	if err != nil {
		return "", false
	}
	for _, k := range prefer {
		if v := strings.TrimSpace(dict[k]); v != "" {
			return v, true
		}
	}
	return "", false
}

func parseBplistStringDict(data []byte) (map[string]string, error) {
	if len(data) < 40 || string(data[:8]) != "bplist00" {
		return nil, fmt.Errorf("not bplist00")
	}
	trailer := data[len(data)-32:]
	offsetSize := int(trailer[6])
	refSize := int(trailer[7])
	numObjects := int(binary.BigEndian.Uint64(trailer[8:16]))
	topObject := int(binary.BigEndian.Uint64(trailer[16:24]))
	tableOff := int(binary.BigEndian.Uint64(trailer[24:32]))
	if offsetSize < 1 || offsetSize > 8 || refSize < 1 || refSize > 8 || numObjects < 1 {
		return nil, fmt.Errorf("bad trailer")
	}
	if tableOff < 0 || tableOff+numObjects*offsetSize > len(data)-32 {
		return nil, fmt.Errorf("bad offset table")
	}
	offsets := make([]int, numObjects)
	for i := 0; i < numObjects; i++ {
		offsets[i] = bplistInt(data[tableOff+i*offsetSize : tableOff+(i+1)*offsetSize])
	}
	var parseObj func(idx int) (any, error)
	parseObj = func(idx int) (any, error) {
		if idx < 0 || idx >= numObjects {
			return nil, fmt.Errorf("bad ref")
		}
		o := offsets[idx]
		if o < 0 || o >= len(data) {
			return nil, fmt.Errorf("bad offset")
		}
		marker := data[o]
		typ := marker >> 4
		nibble := int(marker & 0x0f)
		switch typ {
		case 0x5: // ASCII string
			n, pos, err := bplistSize(data, o, nibble)
			if err != nil {
				return nil, err
			}
			return string(data[pos : pos+n]), nil
		case 0x6: // UTF-16-BE string
			n, pos, err := bplistSize(data, o, nibble)
			if err != nil {
				return nil, err
			}
			raw := data[pos : pos+n*2]
			u := make([]uint16, n)
			for i := 0; i < n; i++ {
				u[i] = binary.BigEndian.Uint16(raw[i*2 : i*2+2])
			}
			return string(utf16.Decode(u)), nil
		case 0xd: // dict
			n, pos, err := bplistSize(data, o, nibble)
			if err != nil {
				return nil, err
			}
			out := map[string]string{}
			for i := 0; i < n; i++ {
				kRef := bplistInt(data[pos+i*refSize : pos+(i+1)*refSize])
				vRef := bplistInt(data[pos+n*refSize+i*refSize : pos+n*refSize+(i+1)*refSize])
				kObj, err := parseObj(kRef)
				if err != nil {
					return nil, err
				}
				vObj, err := parseObj(vRef)
				if err != nil {
					return nil, err
				}
				ks, _ := kObj.(string)
				vs, _ := vObj.(string)
				if ks != "" {
					out[ks] = vs
				}
			}
			return out, nil
		default:
			return nil, fmt.Errorf("unsupported bplist type %x", typ)
		}
	}
	top, err := parseObj(topObject)
	if err != nil {
		return nil, err
	}
	dict, ok := top.(map[string]string)
	if !ok {
		return nil, fmt.Errorf("top is not string dict")
	}
	return dict, nil
}

func bplistSize(data []byte, objOff, nibble int) (n, payloadPos int, err error) {
	if nibble != 0x0f {
		return nibble, objOff + 1, nil
	}
	if objOff+1 >= len(data) {
		return 0, 0, fmt.Errorf("truncated size")
	}
	sizeMarker := data[objOff+1]
	if sizeMarker>>4 != 0x1 {
		return 0, 0, fmt.Errorf("bad size marker")
	}
	sizeBytes := 1 << (sizeMarker & 0x0f)
	start := objOff + 2
	if start+sizeBytes > len(data) {
		return 0, 0, fmt.Errorf("truncated size int")
	}
	return bplistInt(data[start : start+sizeBytes]), start + sizeBytes, nil
}

func bplistInt(b []byte) int {
	var x uint64
	for _, c := range b {
		x = (x << 8) | uint64(c)
	}
	return int(x)
}
