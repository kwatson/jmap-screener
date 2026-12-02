// SPDX-License-Identifier: Apache-2.0

package sieve

import (
	"reflect"
	"testing"
)

func TestMissingStopRules(t *testing.T) {
	hdr := "require [\"fileinto\", \"vnd.stalwart.expressions\"];\nset \"d\" \"$\";\n"
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"empty", "", nil},
		{"no stop", hdr + "set \"rule\" \"1 42 0 0 Newsletters\";\nif address :is \"from\" \"a@b.c\" {\n fileinto :mailboxid \"m1\" \"INBOX\";\n}\n", []string{"Newsletters"}},
		{"with stop", hdr + "set \"rule\" \"1 42 0 1 Newsletters\";\nif address :is \"from\" \"a@b.c\" {\n fileinto \"x\";\n stop;\n}\n", nil},
		{"redirect no stop", "set \"rule\" \"1 7 1 0 Forward all\";\nif true {\n redirect \"x@y.z\";\n}\n", []string{"Forward all"}},
		{"discard no stop", "set \"rule\" \"1 5 0 0 Drop\";\nif true {\n discard;\n}\n", []string{"Drop"}},
		{"reject no stop", "set \"rule\" \"1 6 0 0 Bounce\";\nif true {\n reject \"no\";\n}\n", []string{"Bounce"}},
		{"ereject no stop", "set \"rule\" \"1 6 0 0 EBounce\";\nif true {\n ereject \"no\";\n}\n", []string{"EBounce"}},
		{"discard with stop", "set \"rule\" \"1 5 0 1 Drop\";\nif true {\n discard;\n stop;\n}\n", nil},
		{"no file action", "set \"rule\" \"1 8 2 0 Flag\";\nif true {\n addflag \"\\\\Seen\";\n}\n", nil},
		{"senders and vacation ignored", "set \"rule\" \"1 senders\";\nif true { fileinto \"Junk\"; }\nset \"rule\" \"1 vacation 3\";\nif true { fileinto \"x\"; }\n", nil},
		{"stop in string only", "set \"rule\" \"1 9 0 0 Tricky\";\nif header :contains \"subject\" \"stop;\" {\n fileinto \"a\";\n}\n", []string{"Tricky"}},
		{"multiple", "set \"rule\" \"1 1 0 0 A\";\nif true { fileinto \"a\"; }\nset \"rule\" \"1 2 1 0 B\";\nif true { fileinto \"b\"; stop; }\nset \"rule\" \"1 3 2 0 C D\";\nif true { fileinto :copy \"c\"; }\n", []string{"A", "C D"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MissingStopRules(tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}
