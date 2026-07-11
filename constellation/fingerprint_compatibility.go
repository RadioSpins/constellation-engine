package constellation

import "strconv"

// fingerprintCompatibilitySchemaNamespace is manually versioned. New peakConfig
// fields must be added to the token below; any future hash or extraction constant
// not represented by those knobs requires bumping this schema namespace.
const fingerprintCompatibilitySchemaNamespace = "constellation/fingerprint/v1"

// FingerprintCompatibilityVersion returns a deterministic token identifying the
// reference/query hash compatibility of the currently resolved algorithm.
//
// Match thresholds and false-positive gates are intentionally excluded because
// they affect acceptance policy, not the hashes emitted for indexing or matching.
func FingerprintCompatibilityVersion() string {
	cfg := peakConfigFromEnv()

	return fingerprintCompatibilitySchemaNamespace +
		";localMaxima=" + strconv.FormatBool(cfg.localMaxima) +
		";amplitudeFloorFraction=" + canonicalCompatibilityFloat(cfg.amplitudeFloorFraction) +
		";minFreqHz=" + canonicalCompatibilityFloat(cfg.minFreqHz) +
		";triplet=" + strconv.FormatBool(cfg.triplet)
}

func canonicalCompatibilityFloat(value float64) string {
	if value == 0 {
		return "0"
	}
	return strconv.FormatFloat(value, 'g', -1, 64)
}
