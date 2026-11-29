package proof

import (
	"bytes"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Number is a measured value (observation value, QPS, cost) kept as its JSON number literal, so values
// above 2^53 survive decoding, canonical JSON and digests unchanged.
// Comparisons are exact on the decimal literal, whatever its exponent:
// 1e999999999 is a real, huge value (over every budget, nonzero as a count),
// never rounded and never expanded in memory. A literal that is not a JSON
// number, e.g. "NaN" or "+Inf" from NumberFromFloat, is never usable.
type Number string

var jsonNumber = regexp.MustCompile(`^(-?)(0|[1-9][0-9]*)(?:\.([0-9]+))?(?:[eE]([+-]?[0-9]+))?$`)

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
		return fmt.Errorf("proof: value %s is not a JSON number", s)
	}
	*n = Number(s)
	return nil
}

func (n Number) String() string { return string(n) }

// decimal is an exact value 0.digits × 10^exp. digits has no leading or
// trailing zeros; empty digits means zero.
type decimal struct {
	neg    bool
	digits string
	exp    *big.Int
}

// parse returns the exact value of a JSON number literal.
func (n Number) parse() (decimal, bool) {
	m := jsonNumber.FindStringSubmatch(string(n))
	if m == nil {
		return decimal{}, false
	}
	exp := new(big.Int)
	if m[4] != "" {
		if _, ok := exp.SetString(strings.TrimPrefix(m[4], "+"), 10); !ok {
			return decimal{}, false
		}
	}
	exp.Add(exp, big.NewInt(int64(len(m[2]))))
	digits := m[2] + m[3]
	lead := len(digits) - len(strings.TrimLeft(digits, "0"))
	exp.Sub(exp, big.NewInt(int64(lead)))
	digits = strings.TrimRight(digits[lead:], "0")
	if digits == "" {
		return decimal{exp: new(big.Int)}, true
	}
	return decimal{neg: m[1] == "-", digits: digits, exp: exp}, true
}

func (d decimal) Sign() int {
	switch {
	case d.digits == "":
		return 0
	case d.neg:
		return -1
	default:
		return 1
	}
}

// Cmp compares two decimals exactly.
func (d decimal) Cmp(e decimal) int {
	if ds, es := d.Sign(), e.Sign(); ds != es || ds == 0 {
		return compareInts(ds, es)
	}
	c := d.exp.Cmp(e.exp)
	if c == 0 {
		c = strings.Compare(d.digits, e.digits) // no trailing zeros: a longer suffix is larger
	}
	if d.neg {
		return -c
	}
	return c
}

func compareInts(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// integer returns d as an integer when it is integral and at most 40 digits long.
func (d decimal) integer() (*big.Int, bool) {
	if d.Sign() == 0 {
		return new(big.Int), true
	}
	if !d.exp.IsInt64() || d.exp.Int64() < int64(len(d.digits)) || d.exp.Int64() > 40 {
		return nil, false
	}
	v, _ := new(big.Int).SetString(d.digits+strings.Repeat("0", int(d.exp.Int64())-len(d.digits)), 10)
	if d.neg {
		v.Neg(v)
	}
	return v, true
}

func decimalOf(i int64) decimal { d, _ := Number(strconv.FormatInt(i, 10)).parse(); return d }

// measure returns an observation's value when it is a usable measurement:
// no error, present, a JSON number, and not negative. Counts and durations
// are never negative, so a negative value proves nothing.
func measure(o Observation) (decimal, bool) {
	if o.Error != "" || o.Value == nil {
		return decimal{}, false
	}
	d, ok := o.Value.parse()
	if !ok || d.Sign() < 0 {
		return decimal{}, false
	}
	return d, true
}
