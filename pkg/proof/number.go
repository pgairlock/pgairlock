package proof

import (
	"bytes"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Number is an observation value kept as its JSON number literal, so values
// above 2^53 survive decoding, canonical JSON and digests unchanged.
// Comparisons are exact (math/big). A literal that is not a JSON number,
// e.g. "NaN" or "+Inf" from NumberFromFloat, is never usable as a measurement.
type Number string

var jsonNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// maxExponent bounds the decimal exponent accepted for exact comparison, so
// a literal like 1e999999999 cannot make big.Rat allocate without limit.
const maxExponent = 400

// NumberFromFloat formats f as a Number. NaN and ±Inf give a literal that
// is not a JSON number: such a value is unusable (and does not marshal).
func NumberFromFloat(f float64) Number { return Number(strconv.FormatFloat(f, 'f', -1, 64)) }

func (n Number) valid() bool { return jsonNumber.MatchString(string(n)) }

// MarshalJSON writes the literal unchanged.
func (n Number) MarshalJSON() ([]byte, error) {
	if !n.valid() {
		return nil, fmt.Errorf("proof: %q is not a JSON number", string(n))
	}
	return []byte(n), nil
}

// UnmarshalJSON accepts only an unquoted JSON number.
func (n *Number) UnmarshalJSON(b []byte) error {
	s := string(bytes.TrimSpace(b))
	if !jsonNumber.MatchString(s) {
		return fmt.Errorf("proof: observation value %s is not a JSON number", s)
	}
	*n = Number(s)
	return nil
}

// Rat returns the exact value, or false when the literal is not a JSON
// number or its exponent is out of range.
func (n Number) Rat() (*big.Rat, bool) {
	if !n.valid() {
		return nil, false
	}
	if i := strings.IndexAny(string(n), "eE"); i >= 0 {
		e, err := strconv.Atoi(strings.TrimPrefix(string(n)[i+1:], "+"))
		if err != nil || e > maxExponent || e < -maxExponent {
			return nil, false
		}
	}
	r, ok := new(big.Rat).SetString(string(n))
	return r, ok
}

func (n Number) String() string { return string(n) }

// measure returns an observation's value when it is a usable measurement:
// no error, present, a finite JSON number, and not negative. Counts and
// durations are never negative, so a negative value proves nothing.
func measure(o Observation) (*big.Rat, bool) {
	if o.Error != "" || o.Value == nil {
		return nil, false
	}
	r, ok := o.Value.Rat()
	if !ok || r.Sign() < 0 {
		return nil, false
	}
	return r, true
}
