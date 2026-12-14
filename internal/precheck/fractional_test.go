package precheck_test

import (
	"strings"
	"testing"

	"github.com/dbrmbota/excaly/internal/precheck"
)

func TestValidateFractionalIndexValid(t *testing.T) {
	cases := []struct {
		name string
		key  string
	}{
		{name: "initial", key: "a0"},
		{name: "positive_single_digit", key: "a1"},
		{name: "positive_uppercase_digit", key: "aA"},
		{name: "positive_lowercase_digit", key: "az"},
		{name: "positive_b_zero", key: "b00"},
		{name: "positive_b_non_zero", key: "b01"},
		{name: "positive_c_zero", key: "c000"},
		{name: "positive_max_head", key: "z" + strings.Repeat("0", 26)},
		{name: "positive_max_int_with_frac", key: "z" + strings.Repeat("z", 26) + "V"},
		{name: "negative_Z0", key: "Z0"},
		{name: "negative_Zz", key: "Zz"},
		{name: "negative_Y00", key: "Y00"},
		{name: "negative_Yzz", key: "Yzz"},
		{name: "negative_near_smallest", key: "A" + strings.Repeat("0", 25) + "1"},
		{name: "negative_below_smallest_midpoint", key: "A" + strings.Repeat("0", 26) + "V"},
		{name: "midpoint_simple", key: "a0V"},
		{name: "midpoint_leading_zero_frac", key: "a00V"},
		{name: "midpoint_nested_zeros", key: "a0001"},
		{name: "midpoint_negative", key: "Z0V"},
		{name: "midpoint_negative_leading_zero", key: "Yzz0V"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := precheck.ValidateFractionalIndex(tc.key); err != nil {
				t.Fatalf("ValidateFractionalIndex(%q) = %v, want nil", tc.key, err)
			}
		})
	}
}

func TestValidateFractionalIndexInvalid(t *testing.T) {
	cases := []struct {
		name string
		key  string
	}{
		{name: "empty", key: ""},
		{name: "bad_head_digit_0", key: "0"},
		{name: "bad_head_digit_1", key: "1"},
		{name: "bad_head_digit_2", key: "2"},
		{name: "bad_head_digit_with_suffix", key: "10"},
		{name: "bad_head_dash", key: "-a0"},
		{name: "bad_head_underscore", key: "_a0"},
		{name: "bad_head_utf8", key: "é0"},
		{name: "truncated_a", key: "a"},
		{name: "truncated_b", key: "b0"},
		{name: "truncated_z", key: "z" + strings.Repeat("0", 25)},
		{name: "truncated_Z", key: "Z"},
		{name: "truncated_Y", key: "Y0"},
		{name: "truncated_A", key: "A" + strings.Repeat("0", 25)},
		{name: "smallest_integer_key", key: "A" + strings.Repeat("0", 26)},
		{name: "trailing_zero_frac_a0", key: "a00"},
		{name: "trailing_zero_frac_a0V0", key: "a0V0"},
		{name: "trailing_zero_frac_b00", key: "b000"},
		{name: "trailing_zero_frac_Z0", key: "Z00"},
		{name: "trailing_zero_frac_smallest_plus_0", key: "A" + strings.Repeat("0", 27)},
		{name: "non_base62_hyphen", key: "a0-1"},
		{name: "non_base62_underscore", key: "a0_1"},
		{name: "non_base62_space", key: "a 0"},
		{name: "non_base62_nul", key: "a0\x00"},
		{name: "non_base62_utf8_latin", key: "a0é"},
		{name: "non_base62_utf8_emoji", key: "a0😀"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := precheck.ValidateFractionalIndex(tc.key); err == nil {
				t.Fatalf("ValidateFractionalIndex(%q) = nil, want error", tc.key)
			}
		})
	}
}

func TestValidateFractionalIndexAllHeadsBoundary(t *testing.T) {
	for h := byte('a'); h <= byte('z'); h++ {
		intLen := int(h-'a') + 2
		exact := string(h) + strings.Repeat("0", intLen-1)
		if err := precheck.ValidateFractionalIndex(exact); err != nil {
			t.Fatalf("head %q exact len %d: unexpected error %v", h, intLen, err)
		}
		if err := precheck.ValidateFractionalIndex(exact[:intLen-1]); err == nil {
			t.Fatalf("head %q truncated len %d: expected error", h, intLen-1)
		}
		if err := precheck.ValidateFractionalIndex(exact + "0"); err == nil {
			t.Fatalf("head %q trailing zero frac: expected error", h)
		}
		if err := precheck.ValidateFractionalIndex(exact + "1"); err != nil {
			t.Fatalf("head %q valid frac: unexpected error %v", h, err)
		}
	}

	for h := byte('A'); h <= byte('Z'); h++ {
		intLen := int('Z'-h) + 2
		exact := string(h) + strings.Repeat("0", intLen-1)
		if h == 'A' {
			if err := precheck.ValidateFractionalIndex(exact); err == nil {
				t.Fatalf("head 'A' smallest integer key: expected error")
			}
		} else {
			if err := precheck.ValidateFractionalIndex(exact); err != nil {
				t.Fatalf("head %q exact len %d: unexpected error %v", h, intLen, err)
			}
		}
		if err := precheck.ValidateFractionalIndex(exact[:intLen-1]); err == nil {
			t.Fatalf("head %q truncated len %d: expected error", h, intLen-1)
		}
		if err := precheck.ValidateFractionalIndex(exact + "0"); err == nil {
			t.Fatalf("head %q trailing zero frac: expected error", h)
		}
		if err := precheck.ValidateFractionalIndex(exact + "V"); err != nil {
			t.Fatalf("head %q valid frac: unexpected error %v", h, err)
		}
	}
}

func TestValidateFractionalIndexProgressionVectors(t *testing.T) {
	// Ordered progression vectors matching rocicorp/fractional-indexing@3.2.0 base-62.
	vectors := []string{
		"A" + strings.Repeat("0", 26) + "V",
		"A" + strings.Repeat("0", 25) + "1",
		"Yzz",
		"Z0",
		"Z1",
		"ZA",
		"Za",
		"Zy",
		"Zz",
		"ZzV",
		"a0",
		"a00G",
		"a00V",
		"a01",
		"a0G",
		"a0V",
		"a0l",
		"a1",
		"a9",
		"aA",
		"aZ",
		"aa",
		"az",
		"azV",
		"b00",
		"b00V",
		"b01",
		"bzz",
		"c000",
		"z" + strings.Repeat("z", 26),
		"z" + strings.Repeat("z", 26) + "V",
	}

	var prev string
	for i, key := range vectors {
		if err := precheck.ValidateFractionalIndex(key); err != nil {
			t.Fatalf("vectors[%d] = %q: ValidateFractionalIndex error = %v", i, key, err)
		}
		if i > 0 && prev >= key {
			t.Fatalf("vectors[%d] = %q is not strictly > vectors[%d] = %q", i, key, i-1, prev)
		}
		prev = key
	}
}
