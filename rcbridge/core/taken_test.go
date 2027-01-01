// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"
	"time"
)

var paris = func() *time.Location {
	zone, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		panic(err)
	}
	return zone
}()

func when(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).In(paris).Format("2006-01-02 15:04:05")
}

func TestTakenFromName(t *testing.T) {
	modified := time.Date(2024, 5, 3, 9, 8, 7, 0, paris).UnixMilli()
	for name, expected := range map[string]string{
		"IMG_20230503_142233.jpg":                    "2023-05-03 14:22:33",
		"PXL_20230503_142233123.jpg":                 "2023-05-03 14:22:33",
		"PXL_20230503_142233123.MP.jpg":              "2023-05-03 14:22:33",
		"20230503_142233(0).jpg":                     "2023-05-03 14:22:33",
		"Screenshot_2023-05-03-14-22-33-12_abc.png":  "2023-05-03 14:22:33",
		"WhatsApp Image 2023-05-03 at 14.22.33.jpeg": "2023-05-03 14:22:33",
		"Capture d'écran 2023-05-03 à 14.22.33.png":  "2023-05-03 14:22:33",
		"signal-2023-05-03-14-22-33-123.jpg":         "2023-05-03 14:22:33",
		"IMG-20230503-WA0001.jpg":                    "2023-05-03 12:00:00",
		"IMG-20240503-WA0001.jpg":                    "2024-05-03 09:08:07",
		"2023-05-03.jpg":                             "2023-05-03 12:00:00",
		"IMG_1234.jpg":                               "",
		"DSC20230.jpg":                               "",
		"IMG_20231503.jpg":                           "",
		"IMG_20230231.jpg":                           "",
		"12320230503999.jpg":                         "",
		"photo 20991212.jpg":                         "",
		"1234567890.jpg":                             "",
	} {
		if actual := when(takenFromName(name, modified, paris)); actual != expected {
			t.Errorf("%s: %q instead of %q", name, actual, expected)
		}
	}
}

// A small TIFF file with a date and optionally a time zone.
func exifData(order binary.AppendByteOrder, date string, offset string) []byte {
	data := []byte("II*\x00")
	if order.String() == "BigEndian" {
		data = []byte("MM\x00*")
	}
	entry := func(tag uint16, count int, value uint32) {
		data = order.AppendUint16(data, tag)
		data = order.AppendUint16(data, 2)
		data = order.AppendUint32(data, uint32(count))
		data = order.AppendUint32(data, value)
	}
	data = order.AppendUint32(data, 8)
	data = order.AppendUint16(data, 1)
	entry(0x8769, 1, 26)
	data = order.AppendUint32(data, 0)
	count := 1
	if offset != "" {
		count = 2
	}
	data = order.AppendUint16(data, uint16(count))
	start := uint32(len(data) + count*12 + 4)
	entry(0x9003, 20, start)
	if offset != "" {
		entry(0x9011, 7, start+20)
	}
	data = order.AppendUint32(data, 0)
	return append(append(data, date+"\x00"...), offset+"\x00"...)
}

func box(kind string, parts ...[]byte) []byte {
	content := bytes.Join(parts, nil)
	return slices.Concat(binary.BigEndian.AppendUint32(nil, uint32(len(content)+8)), []byte(kind), content)
}

func TestTakenFromFile(t *testing.T) {
	exif := exifData(binary.LittleEndian, "2023:05:03 14:22:33", "")
	withZone := exifData(binary.BigEndian, "2023:05:03 14:22:33", "+09:00")
	be16 := func(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
	be32 := func(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
	jpeg := func(exif []byte) []byte {
		return slices.Concat([]byte("\xff\xd8\xff\xe0"), be16(18), make([]byte, 16), []byte("\xff\xe1"), be16(uint16(len(exif)+8)),
			[]byte("Exif\x00\x00"), exif, []byte("\xff\xda"))
	}

	heic := func() []byte {
		build := func(position uint32) []byte {
			meta := box("meta", make([]byte, 4),
				box("iinf", make([]byte, 4), be16(2),
					box("infe", []byte{2, 0, 0, 0}, be16(1), be16(0), []byte("hvc1\x00")),
					box("infe", []byte{2, 0, 0, 0}, be16(7), be16(0), []byte("Exif\x00"))),
				box("iloc", []byte{1, 0, 0, 0, 0x44, 0}, be16(2),
					be16(1), be16(0), be16(0), be16(1), be32(1), be32(1),
					be16(7), be16(0), be16(0), be16(1), be32(position), be32(100)))
			return slices.Concat(box("ftyp", []byte("heic"), make([]byte, 4)), meta)
		}
		size := len(build(0)) + 100_000
		return slices.Concat(build(uint32(size)), make([]byte, 100_000), be32(6), []byte("Exif\x00\x00"), exif)
	}()
	seconds := uint32(time.Date(2023, 5, 3, 12, 22, 33, 0, time.UTC).Unix() + 2082844800)
	video := func(seconds uint32) []byte {
		return slices.Concat(box("ftyp", []byte("isom"), make([]byte, 4)), box("mdat", make([]byte, 200_000)),
			box("moov", box("mvhd", make([]byte, 4), be32(seconds), make([]byte, 90)), box("trak")))
	}
	png := slices.Concat([]byte("\x89PNG\r\n\x1a\n"), be32(13), []byte("IHDR"), make([]byte, 17), be32(uint32(len(exif))), []byte("eXIf"), exif, make([]byte, 4))
	webp := slices.Concat([]byte("RIFF\x00\x00\x00\x00WEBPVP8 \x03\x00\x00\x00abc\x00EXIF"),
		binary.LittleEndian.AppendUint32(nil, uint32(len(exif))), exif)

	for _, test := range []struct {
		name     string
		data     []byte
		expected string
	}{
		{"jpeg", jpeg(exif), "2023-05-03 14:22:33"},
		{"time zone", jpeg(withZone), "2023-05-03 07:22:33"},
		{"no clock", jpeg(exifData(binary.LittleEndian, "2000:01:01 00:00:10", "")), ""},
		{"no date", jpeg(exifData(binary.LittleEndian, "    :  :     :  :  ", "")), ""},
		{"raw", exif, "2023-05-03 14:22:33"},
		{"png", png, "2023-05-03 14:22:33"},
		{"webp", webp, "2023-05-03 14:22:33"},
		{"heic", heic, "2023-05-03 14:22:33"},
		{"video", video(seconds), "2023-05-03 14:22:33"},
		{"video without date", video(0), ""},
		{"text", []byte("This is not a photo at all."), ""},
		{"empty", nil, ""},
	} {
		taken, err := takenFromFile(bytes.NewReader(test.data), paris)
		if err != nil || when(taken) != test.expected {
			t.Errorf("%s: %q instead of %q, %v", test.name, when(taken), test.expected, err)
		}
		// Broken files must not do anything bad.
		for i := range test.data {
			if i > 400 {
				break
			}
			broken := slices.Clone(test.data)
			broken[i] ^= 0xff
			takenFromFile(bytes.NewReader(broken), paris)
			takenFromFile(bytes.NewReader(test.data[:i]), paris)
		}
	}
}

func FuzzTaken(f *testing.F) {
	f.Add(exifData(binary.LittleEndian, "2023:05:03 14:22:33", ""))
	f.Fuzz(func(t *testing.T, data []byte) { takenFromFile(bytes.NewReader(data), time.UTC) })
}

func TestPhotoDates(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Nuage": fakeCloud})
	photo := slices.Concat([]byte("\xff\xd8\xff\xe1\x00\x60Exif\x00\x00"), exifData(binary.LittleEndian, "2019:05:03 14:22:33", ""), make([]byte, 50))
	a.write(a.pc+"/DCIM/IMG_1.jpg", string(photo))
	a.write(a.pc+"/DCIM/IMG_2.jpg", "nothing")
	a.write(a.pc+"/DCIM/IMG_20180102_030405.jpg", "name")
	a.write(a.clouds+"/Nuage/IMG_3.jpg", string(photo)+"!")

	load := func() map[string]any {
		a.mustCall("search.start", params{"places": []string{a.pc, "Nuage:"}})
		found := map[string]any{}
		a.wait("photos", func() bool {
			result := a.mustCall("search.photos", params{"types": []string{"jpg"}}).(map[string]any)
			for _, item := range result["items"].([]any) {
				found[item.(map[string]any)["name"].(string)] = item
			}
			return result["loading"] == false
		})
		return found
	}
	year := func(item any) int {
		taken, _ := item.(map[string]any)["taken"].(float64)
		if taken <= 0 {
			return int(taken)
		}
		return time.UnixMilli(int64(taken)).Year()
	}
	items := load()
	expect(t, len(items), 4)
	expect(t, []int{year(items["IMG_1.jpg"]), year(items["IMG_2.jpg"]), year(items["IMG_20180102_030405.jpg"])}, []int{0, 0, 2018})

	all := []any{items["IMG_1.jpg"], items["IMG_2.jpg"], items["IMG_3.jpg"]}
	a.host.SetMetered(true)
	result := a.mustCall("photos.dates", params{"items": all}).(map[string]any)
	expect(t, result["stopped"], "wifi")
	expect(t, len(result["dates"].(map[string]any)), 2)
	a.host.SetMetered(false)
	result = a.mustCall("photos.dates", params{"items": all}).(map[string]any)
	expect(t, result["stopped"], "")
	expect(t, len(result["dates"].(map[string]any)), 3)
	a.mustCall("photos.dated", nil)

	// They are known from now on.
	a.dates = newDates(a.App)
	items = load()
	expect(t, []int{year(items["IMG_1.jpg"]), year(items["IMG_2.jpg"]), year(items["IMG_3.jpg"])}, []int{2019, -1, 2019})
}
