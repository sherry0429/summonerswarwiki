package imgutil

import "encoding/binary"

// jpegOrientation extracts the EXIF orientation tag from a JPEG byte slice.
// It returns 1 when the tag is absent or cannot be parsed.
func jpegOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	i := 2
	for i+1 < len(data) {
		// Skip fill bytes and non-marker bytes between segments.
		for i < len(data) && data[i] != 0xFF {
			i++
		}
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			break
		}
		marker := data[i]
		i++
		if marker == 0xD9 || marker == 0xDA { // EOI or start of scan
			break
		}
		if marker >= 0xD0 && marker <= 0xD7 { // RSTn has no length
			continue
		}
		if i+2 > len(data) {
			break
		}
		segLen := int(data[i])<<8 | int(data[i+1])
		if segLen < 2 || i+segLen > len(data) {
			break
		}
		payload := data[i+2 : i+segLen]
		if marker == 0xE1 && len(payload) >= 6 && string(payload[:6]) == "Exif\x00\x00" {
			if orientation := tiffOrientation(payload[6:]); orientation != 0 {
				return orientation
			}
		}
		i += segLen
	}
	return 1
}

func tiffOrientation(data []byte) int {
	if len(data) < 8 {
		return 0
	}
	var order binary.ByteOrder
	switch string(data[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0
	}
	if order.Uint16(data[2:4]) != 42 {
		return 0
	}
	ifdOffset := int(order.Uint32(data[4:8]))
	if ifdOffset < 0 || ifdOffset+2 > len(data) {
		return 0
	}
	entries := int(order.Uint16(data[ifdOffset : ifdOffset+2]))
	for n := 0; n < entries; n++ {
		entryOffset := ifdOffset + 2 + n*12
		if entryOffset+12 > len(data) {
			break
		}
		tag := order.Uint16(data[entryOffset : entryOffset+2])
		if tag != 0x0112 {
			continue
		}
		valueType := order.Uint16(data[entryOffset+2 : entryOffset+4])
		count := order.Uint32(data[entryOffset+4 : entryOffset+8])
		if valueType != 3 || count < 1 {
			return 0
		}
		value := int(order.Uint16(data[entryOffset+8 : entryOffset+10]))
		if value >= 1 && value <= 8 {
			return value
		}
		return 0
	}
	return 0
}
