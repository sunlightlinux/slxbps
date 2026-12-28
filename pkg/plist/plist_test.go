package plist

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

const hdr = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple Computer//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
`

// A file proplib wrote must come back out byte for byte: that is what
// "we write the same format" means, and it is how xbps decides whether
// the package database needs flushing. The fixture is the files list
// of the zlib package as the C xbps 0.60.7 recorded it.
func TestRoundTripProplibFile(t *testing.T) {
	roundTrip(t, filepath.Join("testdata", "zlib-files.plist"))
}

// TestRoundTripCorpus does the same for every *.plist under
// $SLXBPS_PLIST_CORPUS, e.g. a copy of /var/db/xbps and an unpacked
// repodata archive from a real system.
func TestRoundTripCorpus(t *testing.T) {
	dir := os.Getenv("SLXBPS_PLIST_CORPUS")
	if dir == "" {
		t.Skip("SLXBPS_PLIST_CORPUS not set")
	}
	n := 0
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".plist") {
			if fi, _ := d.Info(); fi != nil && fi.Size() > 0 {
				n++
				roundTrip(t, path)
			}
		}
		return nil
	})
	if n == 0 {
		t.Fatalf("no plist files under %s", dir)
	}
	t.Logf("%d files round-tripped", n)
}

func roundTrip(t *testing.T, path string) {
	t.Helper()
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	o, err := Internalize(want)
	if err != nil {
		t.Errorf("%s: %v", path, err)
		return
	}
	if got := Externalize(o); !bytes.Equal(got, want) {
		t.Errorf("%s: round trip differs from the proplib original", path)
	}
}

func TestExternalizeFormat(t *testing.T) {
	d := NewDict()
	d.SetString("zeta", "a<b>&c")
	d.SetString("alpha", "")
	d.SetBool("yes", true)
	d.SetBool("no", false)
	d.Set("signed", Int(-5))
	d.Set("unsigned", Uint(1<<63))
	d.Set("blob", Data("hi!"))
	d.Set("empty-blob", Data(nil))
	d.Set("empty-array", NewArray())
	d.Set("empty-dict", NewDict())
	a := NewArray()
	a.AddString("x")
	inner := NewDict()
	inner.SetString("k&", "v")
	a.Add(inner)
	d.Set("list", a)

	want := hdr + `<dict>
	<key>alpha</key>
	<string/>
	<key>blob</key>
	<data>aGkh</data>
	<key>empty-array</key>
	<array/>
	<key>empty-blob</key>
	<data/>
	<key>empty-dict</key>
	<dict/>
	<key>list</key>
	<array>
		<string>x</string>
		<dict>
			<key>k&amp;</key>
			<string>v</string>
		</dict>
	</array>
	<key>no</key>
	<false/>
	<key>signed</key>
	<integer>-5</integer>
	<key>unsigned</key>
	<integer>9223372036854775808</integer>
	<key>yes</key>
	<true/>
	<key>zeta</key>
	<string>a&lt;b&gt;&amp;c</string>
</dict>
</plist>
`
	got := string(Externalize(d))
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	back, err := InternalizeDict([]byte(got))
	if err != nil {
		t.Fatal(err)
	}
	if !Equal(d, back) {
		t.Error("parsed copy is not Equal to the original")
	}
}

// What proplib 0.60.7 does at the edges, found by giving it and this
// parser the same input: the base64 of <data> has whole groups of four,
// and a sign without digits is no integer. <data/> is read here though
// not there, see doc/divergences.md.
func TestInternalizeAsProplib(t *testing.T) {
	dict := func(body string) string { return "<plist><dict>" + body + "</dict></plist>" }
	for in, ok := range map[string]bool{
		"<data></data>": true, "<data>YQ==</data>": true, "<data>YWI=</data>": true,
		"<data>YWJj</data>": true, "<data> YQ= =\n</data>": true,
		"<data/>": true, "<data>YQ</data>": false, "<data>YWI</data>": false, "<data>YQ=</data>": false,
		"<data>YQ===</data>": false, "<data>YWJj=</data>": false, "<data>YWJj====</data>": false,
		"<data>=</data>": false, "<data>Y===</data>": false,
		"<data>\n\t\tYW Jj\r\n\tZA = =\n\t</data>": true, "<data>YR==</data>": true,
		"<data>YWJjZ</data>": false, "<data>YQ==YQ==</data>": false, "<data>YQ== !</data>": false,
		"<data>YW!j</data>": false, "<data>YWJj\f</data>": false, "<data>YWJj&#10;</data>": false,
		"<data>YWJj<!-- c --></data>": false,
		`<data size="3">YWJj</data>`:  true, `<data size="0"></data>`: true, `<data size=" +0x3">YWJj</data>`: true,
		`<data size="03">YWJj</data>`: true, `<data size="-1">YQ==</data>`: true,
		`<data size="2">YWJj</data>`: false, `<data size="">YWJj</data>`: false, `<data size="3 ">YWJj</data>`: false,
		`<data size="0x">YWJj</data>`: false, `<data size="0b11">YWJj</data>`: true, `<data size="0B11">YWJj</data>`: true,
		`<data size="0b">YWJj</data>`: false, `<data size="0b2">YWJj</data>`: false,
		"<integer>0b</integer>": false, "<integer>0b2</integer>": false, `<data size="1_0">YWJj</data>`: false,
		`<data sizes="3">YWJj</data>`: false, `<data size="3"/>`: false,
		`<data size="18446744073709551616">YWJj</data>`: false,
		"<integer></integer>":                           true, "<integer> \n </integer>": true, "<integer>+1</integer>": true,
		"<integer>+</integer>": false, "<integer>-</integer>": false, "<integer> -</integer>": false,
		"<integer>\v</integer>": false,
	} {
		if _, err := InternalizeDict(dict("<key>a</key>" + in)); (err == nil) != ok {
			t.Errorf("%q: accepted %v, want %v", in, err == nil, ok)
		}
	}
}

// The values of numbers as proplib makes them: "0b" is binary, and a
// '-' behind a space takes what is over the signed range.
func TestInternalizeNumberValues(t *testing.T) {
	for in, want := range map[string]string{
		"0b11": "3", "0B101": "5", " 0b1": "1", "+0b10": "2", "-0b11": "-3",
		" -18446744073709551615": "1", "\n-9223372036854775809": "9223372036854775807",
		"-9223372036854775808": "-9223372036854775808", " -9223372036854775808": "-9223372036854775808",
		"-9223372036854775809": "", "-18446744073709551615": "", " -18446744073709551616": "",
	} {
		d, err := InternalizeDict("<plist><dict><key>a</key><integer>" + in + "</integer></dict></plist>")
		got := ""
		if err == nil {
			_, got, _ = strings.Cut(string(Externalize(d)), "<integer>")
			got, _, _ = strings.Cut(got, "</integer>")
		}
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Keys iterate in byte order whatever order they were set in: every
// listing the tools print depends on it.
func TestDictOrder(t *testing.T) {
	d := NewDict()
	for _, k := range []string{"b", "a", "_X", "B", "aa", "a-b", "a1"} {
		d.SetString(k, k)
	}
	if got := strings.Join(d.Keys(), " "); got != "B _X a a-b a1 aa b" {
		t.Errorf("order = %q", got)
	}
	d.Remove("a")
	d.SetString("B", "again")
	if got := strings.Join(d.Keys(), " "); got != "B _X a-b a1 aa b" {
		t.Errorf("order after remove/replace = %q", got)
	}
}

func TestInternalizeLeniency(t *testing.T) {
	ok := map[string]string{
		"no preamble":        `<plist><dict><key>a</key><string>b</string></dict></plist>`,
		"comments":           `<!-- c --><plist version="1.0"><!-- c --><dict><!-- c --><key>a</key><!-- c --><true/></dict></plist>`,
		"entities":           `<plist><dict><key>a&amp;b</key><string>&lt;&gt;&amp;&apos;&quot;</string></dict></plist>`,
		"whitespace":         "\n\t <plist>\n<dict>\n<key>a</key>\n<integer>  12</integer>\n</dict>\n</plist>\n",
		"array root":         `<plist><array><string>a</string></array></plist>`,
		"data with newlines": "<plist><dict><key>a</key><data>aG\n\tkh</data></dict></plist>",
		"longest key":        `<plist><dict><key>` + strings.Repeat("k", MaxKey-1) + `&amp;</key><true/></dict></plist>`,
		"empty key":          `<plist><dict><key></key><true/><key>a</key><true/></dict></plist>`,
		"trailing garbage":   `<plist><dict/></plist>trailing`,
	}
	for name, in := range ok {
		if _, err := Internalize([]byte(in)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]string{
		"empty":            ``,
		"not xml":          `garbage`,
		"wrong root":       `<plist><string>a</string></plist>`,
		"unclosed":         `<plist><dict><key>a</key><string>b</string></dict>`,
		"missing value":    `<plist><dict><key>a</key></dict></plist>`,
		"empty key tag":    `<plist><dict><key/><true/></dict></plist>`,
		"bad entity":       `<plist><dict><key>a</key><string>&nbsp;</string></dict></plist>`,
		"bool with body":   `<plist><dict><key>a</key><true></true></dict></plist>`,
		"unknown tag":      `<plist><dict><key>a</key><real>1.0</real></dict></plist>`,
		"dict attribute":   `<plist><dict id="1"/></plist>`,
		"plist attribute":  `<plist foo="1"><dict/></plist>`,
		"empty integer":    `<plist><dict><key>a</key><integer/></dict></plist>`,
		"integer overflow": `<plist><dict><key>a</key><integer>99999999999999999999</integer></dict></plist>`,
		"key and entity":   `<plist><dict><key>` + strings.Repeat("k", MaxKey) + `&amp;</key><true/></dict></plist>`,
		"key too long":     `<plist><dict><key>` + strings.Repeat("k", MaxKey+1) + `</key><true/></dict></plist>`,
		"bad base64":       `<plist><dict><key>a</key><data>!!!</data></dict></plist>`,
		"mismatched end":   `<plist><array><string>a</string></dict></plist>`,
	}
	for name, in := range bad {
		if o, err := Internalize([]byte(in)); err == nil {
			t.Errorf("%s: accepted as %v", name, o)
		}
	}
}

// The parser gathers the entries of the dictionaries that are open in
// one slice: keys out of order and keys that come twice must stay
// within their own dictionary, and the last value of a key is its.
func TestInternalizeKeysInAnyOrder(t *testing.T) {
	const in = `<plist version="1.0"><dict>
<key>m</key><array><string>1</string><dict><key>b</key><string>x</string><key>a</key><string>y</string><key>b</key><string>z</string></dict><string>2</string></array>
<key>z</key><dict><key>q</key><true/><key>c</key><array><array><string>in</string></array></array></dict>
<key>a</key><string>first</string>
<key>z2</key><!-- c --><integer>1</integer>
<key>m2</key><dict></dict>
<key>a</key><string>last &amp; only</string>
</dict></plist>`
	d, err := InternalizeDict([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	want := NewDict()
	inner := NewDict()
	inner.SetString("a", "y")
	inner.SetString("b", "z")
	m := NewArray()
	m.AddString("1")
	m.Add(inner)
	m.AddString("2")
	want.Set("m", m)
	z, c, cc := NewDict(), NewArray(), NewArray()
	cc.AddString("in")
	c.Add(cc)
	z.SetBool("q", true)
	z.Set("c", c)
	want.Set("z", z)
	want.Set("z2", Int(1))
	want.Set("m2", NewDict())
	want.SetString("a", "last & only")
	if got := Externalize(d); !bytes.Equal(got, Externalize(want)) {
		t.Errorf("got\n%s", got)
	}
	// Adding to one that was read must not reach into another.
	d.GetDict("z").SetString("aa", "new")
	d.GetArray("m").AddString("3")
	inner.SetString("bb", "")
	if d.GetArray("m").Get(1).(*Dict).Len() != 2 || d.GetDict("z").Len() != 3 || d.Len() != 5 {
		t.Errorf("a change of one dictionary shows in another:\n%s", Externalize(d))
	}
}

// A string or a key that is kept of a list must not keep the text of
// the list: "slxbps history" keeps a few of each of its entries.
func TestStringsDoNotKeepTheText(t *testing.T) {
	xml := []byte(`<plist version="1.0"><dict><key>first</key><string>value</string><key>rest</key><string>` +
		strings.Repeat("x", 1<<20) + `</string></dict></plist>`)
	var kept []string
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := 0; i < 64; i++ {
		d, err := InternalizeDict(xml)
		if err != nil {
			t.Fatal(err)
		}
		kept = append(kept, d.Keys()[0], d.Str("first"))
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if n := int64(after.HeapAlloc) - int64(before.HeapAlloc); n > 16<<20 {
		t.Errorf("%d bytes are kept for %d short strings", n, len(kept))
	}
	runtime.KeepAlive(kept)

	// What is kept as a whole reads the same.
	a, err := InternalizeDict(xml)
	b, err2 := InternalizeWhole(string(xml))
	if err != nil || err2 != nil || !Equal(a, b) {
		t.Errorf("read as a whole: %v, %v, or another dictionary", err, err2)
	}
}

func TestNumbers(t *testing.T) {
	for in, want := range map[string]Number{
		"0":                    Int(0),
		"42":                   Int(42),
		"-42":                  Int(-42),
		"+7":                   Int(7),
		"0x10":                 Uint(16),
		"010":                  Int(8), // strtoll base 0: octal
		"9223372036854775807":  Int(1<<63 - 1),
		"9223372036854775808":  Uint(1 << 63),
		"18446744073709551615": Uint(1<<64 - 1),
		"-9223372036854775808": Int(-1 << 63),
	} {
		d, err := InternalizeDict([]byte(`<plist><dict><key>n</key><integer>` + in + `</integer></dict></plist>`))
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if got, _ := d.GetNumber("n"); got != want {
			t.Errorf("%s = %+v, want %+v", in, got, want)
		}
	}
	// Refused as proplib refuses them, with the errno of strtoll; what
	// is wrong in another way has none.
	for in, rng := range map[string]bool{
		"18446744073709551616": true, "-9223372036854775809": true, "0x10000000000000000": true,
		"12x": false,
	} {
		_, err := InternalizeDict([]byte(`<plist><dict><key>n</key><integer>` + in + `</integer></dict></plist>`))
		if !errors.Is(err, ErrSyntax) || errors.Is(err, syscall.ERANGE) != rng {
			t.Errorf("%s: %v, want out of range %v", in, err, rng)
		}
	}
	for in, want := range map[string]error{
		`size="18446744073709551616"`: syscall.ERANGE, `size="18446744073709551616x"`: syscall.ERANGE,
		`size=" -18446744073709551616"`: syscall.ERANGE, `size="0x10000000000000000"`: syscall.ERANGE,
		`size="02000000000000000000000 "`: syscall.ERANGE,
		`size="9223372036854775807"`:      syscall.ENOMEM, `size="-2"`: syscall.ENOMEM,
		`size="5"`: nil, `size="18446744073709551615"`: nil, `size="x"`: nil, `size="1x8446744073709551616"`: nil,
		`size="281474976710656x"`: nil, `sizes="18446744073709551616"`: nil,
	} {
		_, err := InternalizeDict(`<plist><dict><key>d</key><data ` + in + `>YWJj</data></dict></plist>`)
		var e syscall.Errno
		if !errors.Is(err, ErrSyntax) || errors.As(err, &e) != (want != nil) || (want != nil && e != want) {
			t.Errorf("%s: %v, want %v", in, err, want)
		}
	}
	if !Equal(Int(5), Uint(5)) || Equal(Int(-1), Uint(1<<64-1)) {
		t.Error("mixed-signedness equality")
	}
}

func TestDeepNestingIsRefused(t *testing.T) {
	in := "<plist>" + strings.Repeat("<array>", maxDepth+10) + strings.Repeat("</array>", maxDepth+10) + "</plist>"
	if _, err := Internalize([]byte(in)); err == nil {
		t.Error("nesting beyond maxDepth accepted")
	}
}

func TestFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.plist")
	d := NewDict()
	d.SetString("pkgver", "foo-1.0_1")
	if err := WriteFile(path, d); err != nil {
		t.Fatal(err)
	}
	back, err := DictFromFile(path)
	if err != nil || !Equal(d, back) {
		t.Fatalf("DictFromFile: %v", err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Errorf("temporary file left behind: %v", ents)
	}
	if _, err := DictFromFile(filepath.Join(dir, "missing")); !os.IsNotExist(err) {
		t.Errorf("missing file: %v", err)
	}
}
