// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/model"
)

// addCheapUser makes a user whose password takes no time to check, for a
// test that makes hundreds of tries.
func (ts *testServer) addCheapUser(t *testing.T, name string) {
	t.Helper()
	pw := model.Password{Hash: make([]byte, 32), Salt: make([]byte, 16), Iter: 1}
	if _, err := ts.db.CreateUser(context.Background(), name, &pw, true, ts.now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
}

// useUp counts tries at a key until the limit over all addresses refuses
// one, and returns how many it took.
func (ts *testServer) useUp(key string) int {
	for n := 0; ; n++ {
		if _, _, ok := ts.names.Take(key); !ok {
			return n
		}
	}
}

// TestParallelSignIns: tries sent at the same moment are counted before their
// passwords are checked, so that no more of them are checked than one after
// the other would be (D112).
func TestParallelSignIns(t *testing.T) {
	ts := newTestServer(t)
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	for _, c := range []struct {
		name, method, target, token, from string
		body                              any
	}{
		{"a wrong password", "POST", "/api/v1/auth/login", "", "192.0.2.1:1", login("ada", "wrong horse!", "d")},
		{"an unknown name", "POST", "/api/v1/auth/login", "", "192.0.2.2:1", login("nobody", "wrong horse!", "d")},
		{"a change of password", "PUT", "/api/v1/auth/me/password", a.Token, "192.0.2.3:1",
			map[string]any{"current": "wrong horse!", "new": "a longer horse"}},
	} {
		codes := make([]int, 20)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() { codes[i] = ts.call(t, c.method, c.target, c.token, c.from, c.body, nil).Code })
		}
		wg.Wait()
		got := map[int]int{}
		for _, code := range codes {
			got[code]++
		}
		if got[401] != loginTries || got[429] != len(codes)-loginTries {
			t.Errorf("%s, twenty at once: %v, want %d times 401 and the rest 429", c.name, got, loginTries)
		}
	}
}

// TestWhatATryCosts: a right password costs nothing, and neither does a try
// that ended before a password was looked at. A refusal costs nothing more.
func TestWhatATryCosts(t *testing.T) {
	ts := newTestServer(t)
	ts.addUser(t, "ada", "correct horse", true)
	const from = "192.0.2.1:1"
	try := func(password string) int {
		return ts.call(t, "POST", "/api/v1/auth/login", "", from, login("ada", password, "d"), nil).Code
	}
	for i := range loginTries + 1 {
		if code := try("correct horse"); code != 200 {
			t.Fatalf("right password %d: %d", i+1, code)
		}
	}
	// A client that went away before its password was looked at.
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	body, _ := json.Marshal(login("ada", "wrong horse!", "d"))
	for range loginTries + 1 {
		req := httptest.NewRequestWithContext(gone, "POST", "/api/v1/auth/login", strings.NewReader(string(body)))
		req.RemoteAddr = from
		rec := httptest.NewRecorder()
		ts.Handler().ServeHTTP(rec, req)
		if rec.Code != 500 {
			t.Fatalf("a cancelled try: %d", rec.Code)
		}
	}
	for i := range loginTries {
		if code := try("wrong horse!"); code != 401 {
			t.Fatalf("wrong password %d: %d", i+1, code)
		}
	}
	if code := try("correct horse"); code != 429 {
		t.Fatalf("after %d wrong ones: %d", loginTries, code)
	}
	// Only the wrong ones were counted at the name.
	if n := ts.useUp(auth.NameKey("ada")); n != nameTries-loginTries {
		t.Fatalf("%d tries are left at the name, want %d", n, nameTries-loginTries)
	}
}

// TestNameLimit: wrong passwords at one name are limited over all addresses
// together, whether or not anyone has the name, and with nothing in the
// answers that tells the two apart (D112).
func TestNameLimit(t *testing.T) {
	ts := newTestServer(t)
	ts.addCheapUser(t, "ada")
	for n := range nameTries {
		from := fmt.Sprintf("192.0.2.%d:1", n/loginTries)
		name := []string{"ada", "ADA", "Ada"}[n%3]
		if rec := ts.call(t, "POST", "/api/v1/auth/login", "", from, login(name, "wrong horse!", "d"), nil); rec.Code != 401 {
			t.Fatalf("try %d: %d", n+1, rec.Code)
		}
	}
	// Nobody has this name. Its tries are counted here and not sent, since
	// each would be hashed in full.
	if n := ts.useUp(auth.NameKey("nobody")); n != nameTries {
		t.Fatalf("%d tries at a name nobody has, want %d", n, nameTries)
	}
	refused := func(name string) string {
		rec := ts.call(t, "POST", "/api/v1/auth/login", "", "192.0.2.200:1", login(name, "wrong horse!", "d"), nil)
		if rec.Code != 429 || rec.Header().Get("Retry-After") != "600" {
			t.Errorf("%s: %d, Retry-After %q", name, rec.Code, rec.Header().Get("Retry-After"))
		}
		return fmt.Sprint(rec.Code, rec.Header(), rec.Body.String())
	}
	if a, b := refused("aDa"), refused("nobody"); a != b {
		t.Errorf("a name somebody has: %s\na name nobody has: %s", a, b)
	}
	// Refused at the name, the address has lost none of its own tries, and
	// another name can be tried from it.
	for i := range loginTries {
		if rec := ts.call(t, "POST", "/api/v1/auth/login", "", "192.0.2.200:1", login("noor", "wrong horse!", "d"), nil); rec.Code != 401 {
			t.Fatalf("another name, try %d: %d", i+1, rec.Code)
		}
	}
	ts.advance(nameWindow)
	if rec := ts.call(t, "POST", "/api/v1/auth/login", "", "192.0.2.200:1", login("ada", "wrong horse!", "d"), nil); rec.Code != 401 {
		t.Fatalf("ten minutes later: %d", rec.Code)
	}
}

// TestOneAddressDoesNotLockAName: an address that tries a name as often as it
// may, for as long as it likes, leaves the person their sign-in from another.
// So do two.
func TestOneAddressDoesNotLockAName(t *testing.T) {
	ts := newTestServer(t)
	ts.addUser(t, "ada", "correct horse", true)
	key := auth.NameKey("ada")
	for range 30 { // minutes
		for _, addr := range []string{"192.0.2.1", "192.0.2.2"} {
			for range loginTries {
				if _, _, ok := ts.logins.Take(addr); !ok {
					t.Fatal("the address is refused within its own limit")
				}
				if _, _, ok := ts.names.Take(key); !ok {
					t.Fatal("two addresses used the name up")
				}
			}
		}
		ts.advance(time.Minute)
	}
	if rec := ts.call(t, "POST", "/api/v1/auth/login", "", "192.0.2.3:1", login("ada", "correct horse", "d"), nil); rec.Code != 200 {
		t.Fatalf("the person, from another address: %d", rec.Code)
	}
}

// TestNameLimitAndThoseSignedIn: a name that is used up takes nothing from
// the devices of its person: their tokens work, they change their password,
// and they let another device in with a code. Wrong tries at the change have
// a count of the person's own, over all addresses too.
func TestNameLimitAndThoseSignedIn(t *testing.T) {
	ts := newTestServer(t)
	ada := ts.signIn(t, "ada", true, "phone")
	ts.useUp(auth.NameKey("ada"))
	if rec := ts.call(t, "GET", "/api/v1/auth/me", ada, "", nil, nil); rec.Code != 200 {
		t.Fatalf("a signed-in device: %d", rec.Code)
	}
	if _, signed := ts.pair(t, "tv", ada, "", nil); signed.User.Name != "ada" {
		t.Fatalf("a device let in with a code: %+v", signed)
	}
	change := func(current string) int {
		return ts.call(t, "PUT", "/api/v1/auth/me/password", ada, "", map[string]any{"current": current, "new": "correct horse"}, nil).Code
	}
	if code := change("correct horse"); code != 204 {
		t.Fatalf("a change of password: %d", code)
	}
	ts.useUp("person 1")
	if code := change("correct horse"); code != 429 {
		t.Fatalf("a change after too many wrong tries at it: %d", code)
	}
}

// TestSetupCodeBeforeThePassword: a wrong setup code is refused before the
// password is looked at, so that nothing is hashed for it, and a right one
// costs no try.
func TestSetupCodeBeforeThePassword(t *testing.T) {
	ts := newTestServer(t)
	code, err := ts.db.SetupCode(context.Background(), auth.NewSetupCode)
	if err != nil {
		t.Fatal(err)
	}
	setup := func(from, code, password string) (int, string) {
		var e apiError
		rec := ts.call(t, "POST", "/api/v1/setup", "", from, map[string]any{"code": code, "name": "ada", "password": password,
			"device": map[string]string{"id": "browser"}}, &e)
		return rec.Code, e.Error.Code
	}
	// HashPassword refuses a short password before it hashes: an answer
	// that is about the code was given before it.
	for _, wrong := range []string{"ABCD-EFGH", "not a code"} {
		if c, e := setup("192.0.2.1:1", wrong, "short"); c != 403 || e != "wrong_code" {
			t.Errorf("code %q with a short password: %d %s, want 403 wrong_code", wrong, c, e)
		}
	}
	for range setupTries + 1 {
		if c, e := setup("192.0.2.2:1", code, "short"); c != 400 || e != "weak_password" {
			t.Fatalf("the right code with a short password: %d %s", c, e)
		}
	}
	codes := make([]int, 20)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() { codes[i], _ = setup("192.0.2.3:1", "ABCD-EFGH", "correct horse") })
	}
	wg.Wait()
	looked := 0
	for _, c := range codes {
		if c == 403 {
			looked++
		}
	}
	if looked != setupTries {
		t.Errorf("%d of twenty wrong codes at once were looked at, want %d", looked, setupTries)
	}
}

// TestClientAddr: a client's address is the one its request arrived from,
// unless a proxy the admin named passed it on (D112).
func TestClientAddr(t *testing.T) {
	named := []string{"127.0.0.1/32", "::1/128", "198.51.100.0/24", "2001:db8:1::/64"}
	for _, c := range []struct {
		name    string
		proxies []string
		peer    string
		xff     []string
		want    string
	}{
		{"no proxy named", nil, "127.0.0.1:1", []string{"192.0.2.9"}, "127.0.0.1"},
		{"a peer that is not one", named, "192.0.2.1:1", []string{"192.0.2.9"}, "192.0.2.1"},
		{"a proxy that says nothing", named, "127.0.0.1:1", nil, "127.0.0.1"},
		{"a proxy", named, "127.0.0.1:1", []string{"192.0.2.9"}, "192.0.2.9"},
		{"a proxy, over IPv6", named, "[::1]:1", []string{"2001:db8:2::9"}, "2001:db8:2::9"},
		{"what the client wrote is not read", named, "127.0.0.1:1", []string{"192.0.2.66, 192.0.2.9"}, "192.0.2.9"},
		{"nor is it checked", named, "127.0.0.1:1", []string{"nonsense,, 192.0.2.9"}, "192.0.2.9"},
		{"two proxies", named, "127.0.0.1:1", []string{"192.0.2.66, 192.0.2.9 ,\t198.51.100.7"}, "192.0.2.9"},
		{"two proxies, a line each", named, "127.0.0.1:1", []string{"192.0.2.66", "192.0.2.9", "198.51.100.7"}, "192.0.2.9"},
		{"one address, two spellings", named, "[::ffff:127.0.0.1]:1", []string{"::ffff:192.0.2.9"}, "192.0.2.9"},
		{"proxies only", named, "127.0.0.1:1", []string{"198.51.100.7, 127.0.0.1"}, "127.0.0.1"},
		{"no address", named, "127.0.0.1:1", []string{"192.0.2.9, unknown"}, "127.0.0.1"},
		{"no address behind a proxy", named, "127.0.0.1:1", []string{"192.0.2.9, unknown, 198.51.100.7"}, "127.0.0.1"},
		{"an address with a port", named, "127.0.0.1:1", []string{"192.0.2.9:4000"}, "127.0.0.1"},
		{"an empty header", named, "127.0.0.1:1", []string{""}, "127.0.0.1"},
		{"an empty end", named, "127.0.0.1:1", []string{"192.0.2.9, "}, "127.0.0.1"},
		{"a link-local peer", named, "[fe80::1%eth0]:1", []string{"192.0.2.9"}, "fe80::1%eth0"},
	} {
		s := &Server{}
		for _, p := range c.proxies {
			s.proxies = append(s.proxies, netip.MustParsePrefix(p))
		}
		r := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
		r.RemoteAddr = c.peer
		for _, line := range c.xff {
			r.Header.Add("X-Forwarded-For", line)
		}
		if got := s.clientAddr(r).String(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// TestAddressKey: an IPv6 address is counted with its /64, which one machine
// has the whole of, and a link-local one alone, by the network it is on.
func TestAddressKey(t *testing.T) {
	key := func(addr string) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
		r.RemoteAddr = addr
		return (&Server{}).clientKey(r)
	}
	for _, same := range [][2]string{
		{"[2001:db8:0:1::1]:1", "[2001:db8:0:1:ffff:ffff:ffff:ffff]:2"},
		{"192.0.2.1:1", "[::ffff:192.0.2.1]:2"},
		{"[fe80::1%eth0]:1", "[fe80::1%eth0]:2"},
	} {
		if key(same[0]) != key(same[1]) {
			t.Errorf("%s is %s, and %s is %s", same[0], key(same[0]), same[1], key(same[1]))
		}
	}
	for _, other := range [][2]string{
		{"[2001:db8:0:1::1]:1", "[2001:db8:0:2::1]:1"},
		{"192.0.2.1:1", "192.0.2.2:1"},
		{"[::ffff:192.0.2.1]:1", "[::ffff:192.0.2.2]:1"},
		{"[fe80::1%eth0]:1", "[fe80::2%eth0]:1"},
		{"[fe80::1%eth0]:1", "[fe80::1%eth1]:1"},
	} {
		if key(other[0]) == key(other[1]) {
			t.Errorf("%s and %s are both %s", other[0], other[1], key(other[0]))
		}
	}
}

// TestOneNetworkOfIPv6: one machine that sends each request from another
// address of its /64 has one address's limits, for passwords, for setup codes
// and for pairings.
func TestOneNetworkOfIPv6(t *testing.T) {
	ts := newTestServer(t)
	n := 0
	next := func() string { n++; return fmt.Sprintf("[2001:db8:0:1::%x]:1", n) }
	setup := map[string]any{"code": "ABCD-EFGH", "name": "ada", "password": "correct horse", "device": map[string]string{"id": "d"}}
	for i := range setupTries + 1 {
		want := 403
		if i == setupTries {
			want = 429
		}
		if rec := ts.call(t, "POST", "/api/v1/setup", "", next(), setup, nil); rec.Code != want {
			t.Errorf("setup code %d: %d, want %d", i+1, rec.Code, want)
		}
	}
	ts.addCheapUser(t, "ada")
	for i := range loginTries + 1 {
		want := 401
		if i == loginTries {
			want = 429
		}
		if rec := ts.call(t, "POST", "/api/v1/auth/login", "", next(), login("ada", "wrong horse!", "d"), nil); rec.Code != want {
			t.Errorf("password %d: %d, want %d", i+1, rec.Code, want)
		}
	}
	started := 0
	for range 2 * pairStartsMinute {
		if _, code := ts.startPairing(t, next(), "tv"); code == 200 {
			started++
		}
	}
	if started != maxOpenFrom {
		t.Errorf("%d pairings wait, want %d", started, maxOpenFrom)
	}
	if _, _, ok := ts.pairStarts.Take("2001:db8:0:1::/64"); ok {
		t.Error("the starts were not counted together")
	}
}

// TestBehindANamedProxy: behind a proxy that the admin named, one client's
// wrong tries are its own. The local admin token is refused as it is behind
// any proxy, whatever address the proxy gives.
func TestBehindANamedProxy(t *testing.T) {
	ts := newTestServer(t)
	ts.proxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	ts.addUser(t, "ada", "correct horse", true)
	send := func(method, target, token, client string, body any) int {
		req := httptest.NewRequest(method, target, strings.NewReader(string(mustJSON(body))))
		req.RemoteAddr = "127.0.0.1:5000"
		req.Header.Set("X-Forwarded-For", client)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		ts.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	for i := range loginTries + 1 {
		// A client that writes the header itself changes nothing.
		client := "192.0.2." + strconv.Itoa(100+i) + ", 192.0.2.1"
		want := 401
		if i == loginTries {
			want = 429
		}
		if code := send("POST", "/api/v1/auth/login", "", client, login("ada", "wrong horse!", "d")); code != want {
			t.Fatalf("wrong password %d: %d, want %d", i+1, code, want)
		}
	}
	if code := send("POST", "/api/v1/auth/login", "", "192.0.2.2", login("ada", "correct horse", "d")); code != 200 {
		t.Fatalf("another client of the proxy: %d", code)
	}
	for _, client := range []string{"192.0.2.1", "127.0.0.1", "::1", "nonsense"} {
		if code := send("GET", "/api/v1/admin/users", ts.adminToken, client, nil); code != 401 {
			t.Errorf("the local admin token for %s: %d, want 401", client, code)
		}
		if code := send("GET", "/api/v1/admin/setup-code", ts.adminToken, client, nil); code != 401 {
			t.Errorf("the setup code for %s: %d, want 401", client, code)
		}
	}
}

// TestPairingsOfOneAddress: one address has at most maxOpenFrom pairings
// waiting, and gets a place back when one is approved or runs out.
func TestPairingsOfOneAddress(t *testing.T) {
	ts := newTestServer(t)
	ada := ts.signIn(t, "ada", true, "phone")
	const from = "192.0.2.1:1"
	start := func() (pairStart, int) { t.Helper(); return ts.startPairing(t, from, "tv") }
	first, _ := start()
	ts.advance(time.Minute)
	for range maxOpenFrom - 1 {
		if _, code := start(); code != 200 {
			t.Fatalf("within the cap: %d", code)
		}
	}
	rec := ts.call(t, "POST", "/api/v1/auth/pair/start", "", from, map[string]any{"device": map[string]string{"id": "tv"}}, nil)
	if rec.Code != 429 || rec.Header().Get("Retry-After") != "540" {
		t.Fatalf("one too many: %d, Retry-After %q, want 540, when the first runs out", rec.Code, rec.Header().Get("Retry-After"))
	}
	if _, code := ts.startPairing(t, "192.0.2.2:1", "tv"); code != 200 {
		t.Fatalf("another address: %d", code)
	}

	// Approved, a pairing waits no longer, before its device collects its
	// token and after.
	if rec := ts.call(t, "POST", "/api/v1/auth/pair/approve", ada, "", map[string]any{"code": first.Code}, nil); rec.Code != 204 {
		t.Fatalf("approve: %d", rec.Code)
	}
	if _, code := start(); code != 200 {
		t.Fatalf("after an approval: %d", code)
	}
	ts.advance(time.Minute)
	if rec := ts.call(t, "POST", "/api/v1/auth/pair/poll", "", "", map[string]string{"code": first.Code, "secret": first.Secret}, nil); rec.Code != 200 {
		t.Fatalf("collect: %d", rec.Code)
	}
	if _, code := start(); code != 429 {
		t.Fatalf("the used one gave its place back twice: %d", code)
	}

	// Run out, all of them give their places back.
	ts.advance(pairFor)
	got := make([]int, 9)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() { _, got[i] = ts.startPairing(t, from, "tv") })
	}
	wg.Wait()
	started := 0
	for _, code := range got {
		if code == 200 {
			started++
		}
	}
	if started != maxOpenFrom {
		t.Fatalf("%d of nine started at once after the others ran out, want %d", started, maxOpenFrom)
	}
	if n := len(ts.pairWaits.by); n != maxOpenFrom {
		t.Fatalf("%d pairings remembered, want %d", n, maxOpenFrom)
	}
}
