package constellation

import (
	"reflect"
	"testing"
)

func TestPeakConfigFieldsStayCoveredByCompatibilityToken(t *testing.T) {
	if fields := reflect.TypeOf(peakConfig{}).NumField(); fields != 4 {
		t.Fatalf(
			"peakConfig has %d fields; update FingerprintCompatibilityVersion or bump its schema namespace",
			fields,
		)
	}
}
