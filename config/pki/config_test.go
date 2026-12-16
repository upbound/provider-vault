/*
Copyright 2026 Upbound Inc.
*/

package pki

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestSuppressEmptyZeroDuration(t *testing.T) {
	type args struct {
		old string
		new string
	}
	type want struct {
		suppress bool
	}

	cases := map[string]struct {
		args args
		want want
	}{
		"EmptyStateZeroSeconds": {
			args: args{old: "", new: "0s"},
			want: want{suppress: true},
		},
		"ZeroSecondsEmptyConfig": {
			args: args{old: "0s", new: ""},
			want: want{suppress: true},
		},
		"EmptyStateBareZero": {
			args: args{old: "", new: "0"},
			want: want{suppress: true},
		},
		"EmptyStateZeroMinutes": {
			args: args{old: "", new: "0m"},
			want: want{suppress: true},
		},
		"EmptyStateNonZero": {
			args: args{old: "", new: "30s"},
			want: want{suppress: false},
		},
		"NonZeroStateZeroConfig": {
			args: args{old: "30s", new: "0s"},
			want: want{suppress: false},
		},
		"EmptyStateInvalidDuration": {
			args: args{old: "", new: "soon"},
			want: want{suppress: false},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := suppressEmptyZeroDuration("not_before_duration", tc.args.old, tc.args.new, nil)
			if diff := cmp.Diff(tc.want.suppress, got); diff != "" {
				t.Errorf("suppressEmptyZeroDuration(%q, %q): -want, +got:\n%s", tc.args.old, tc.args.new, diff)
			}
		})
	}
}
