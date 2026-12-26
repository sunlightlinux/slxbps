package xbps

import (
	"encoding/hex"
	"testing"
)

// The hashes are what "openssl x509 -subject_hash" of OpenSSL 3.5.10
// prints for certificates with these names.
func TestNameHash(t *testing.T) {
	for _, tc := range []struct{ what, der, want string }{
		{"spaces and capitals", "3038310b300906035504061302524f31183016060355040a0c0f202054776f202020576f7264732020310f300d06035504030c06546845204341", "81564ca4"},
		{"a set of three", "3033310b300906035504061302524f3124300806035504030c0178300a060355040b0c035a6564300c060355040a0c05416c706861", "a368c401"},
		{"UTF-8", "30183116301406035504030c0dc898544546414e20c482202042", "71ad6204"},
		{"T61String", "3039310b300906035504061302524f31173015060355040a140ec9202020536f6369e974e92020583111300f06035504031308426d70204e616d65", "8ae5b0a4"},
		{"BMPString", "3047310b300906035504061302524f31253023060355040a1e1c00c90020002000200053006f0063006900e9007400e90020002000583111300f06035504031308426d70204e616d65", "8ae5b0a4"},
		{"IA5String", "302f310c300a06035504030c03612062311f301d06092a864886f70d0109011610524f4f54404578616d706c652e4f5247", "98840557"},
	} {
		der, err := hex.DecodeString(tc.der)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := nameHash(der); !ok || got != tc.want {
			t.Errorf("%s: %q, %v, want %q", tc.what, got, ok, tc.want)
		}
	}
	for _, der := range []string{"", "30", "3003310130", "0c0161"} {
		b, _ := hex.DecodeString(der)
		if got, ok := nameHash(b); ok {
			t.Errorf("%s: %q", der, got)
		}
	}
}
