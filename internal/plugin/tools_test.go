package plugin

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"
)

func TestExecutableManifest(t *testing.T) {
	const source = `{"apiVersion":3,"id":"work/tools","name":"Tools","executable":"bbflow-work","version":"1.0.0","tools":[{"id":"work/tool","name":"Tool","program":"tool","terminal":{}}]}`
	m, err := ParseManifest([]byte(source))
	if err != nil || m.Update || !m.HasSessionTool() {
		t.Fatal(m, err)
	}
	for _, pair := range [][2]string{
		{`"apiVersion":3`, `"apiVersion":2`},
		{`"version":"1.0.0"`, `"version":"2.0"`},
		{`"executable":"bbflow-work"`, `"executable":"./bbflow-work"`},
		{`"terminal":{}`, `"terminal":{},"icon":"https://example.com/evil.png"`},
		{`"terminal":{}`, `"terminal":{},"usage":{"command":"echo"}`},
		{`"terminal":{}`, `"terminal":{},"models":{"source":"plugin","command":"echo"}`},
		{`"tools":[`, `"tools":[{"id":"work/tool","name":"Other","program":"other","terminal":{}},`},
	} {
		if _, err := ParseManifest([]byte(strings.Replace(source, pair[0], pair[1], 1))); err == nil {
			t.Errorf("accepted %s", pair[1])
		}
	}
	for _, size := range []int{1, 128, 129} {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, size, size))); err != nil {
			t.Fatal(err)
		}
		icon := "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
		m.Tools[0].Icon = icon
		if err := ValidateManifest(m, OriginExternal); (err == nil) != (size <= 128) {
			t.Fatal(size, err)
		}
		if Describe(NewExternal(m.Members()[0])).Icon != icon {
			t.Fatal("lost icon")
		}
	}
	if Compatibility([]Manifest{m}, "[2,3]") != "" || Compatibility([]Manifest{m}, "") == "" || !strings.Contains(Compatibility([]Manifest{m}, "[4]"), m.Name) {
		t.Fatal("incorrect API warning")
	}
}
