package term

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestDetectDoesNotTreatCharacterDevicesOrBuffersAsTerminals(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out bytes.Buffer
	if got := Detect(f, &out, &out); got != (Capabilities{}) {
		t.Fatalf("detected non-terminal as terminal: %+v", got)
	}
	if got := Detect(strings.NewReader(""), &out, &out); got != (Capabilities{}) {
		t.Fatalf("buffer capabilities: %+v", got)
	}
}
