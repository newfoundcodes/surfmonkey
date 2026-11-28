package redisx

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestClientOptionsNeedsAnAddress(t *testing.T) {
	for _, addr := range []string{"", "   ", "\t\n"} {
		if _, err := ClientOptions(Options{Address: addr}); err == nil || !strings.Contains(err.Error(), "address is required") {
			t.Errorf("address %q: err = %v", addr, err)
		}
	}
}

func TestClientOptionsTakesAHostAndPort(t *testing.T) {
	o, err := ClientOptions(Options{Address: " cache.internal:6380 ", Username: "u", Password: "p", DB: 3})
	if err != nil {
		t.Fatal(err)
	}
	if o.Addr != "cache.internal:6380" || o.Username != "u" || o.Password != "p" || o.DB != 3 {
		t.Fatalf("%+v", o)
	}
	if o.TLSConfig != nil {
		t.Fatalf("TLS was not asked for: %+v", o.TLSConfig)
	}
}

func TestClientOptionsTakesAURLAndTheFieldsWinOverIt(t *testing.T) {
	o, err := ClientOptions(Options{Address: "redis://urluser:urlpass@cache.internal:6381/2"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Addr != "cache.internal:6381" || o.Username != "urluser" || o.Password != "urlpass" || o.DB != 2 {
		t.Fatalf("the URL was not read: %+v", o)
	}

	o, err = ClientOptions(Options{Address: "redis://urluser:urlpass@cache.internal:6381/2", Username: "u", Password: "p", DB: 5})
	if err != nil {
		t.Fatal(err)
	}
	if o.Username != "u" || o.Password != "p" || o.DB != 5 {
		t.Fatalf("a field of Options should win over the URL: %+v", o)
	}
}

func TestClientOptionsRefusesAnAddressThatIsNotAURL(t *testing.T) {
	_, err := ClientOptions(Options{Address: "http://cache.internal:6379"})
	if err == nil || !strings.HasPrefix(err.Error(), "redis: ") {
		t.Fatalf("err = %v", err)
	}
}

func TestClientOptionsTLS(t *testing.T) {
	plain, err := ClientOptions(Options{Address: "cache.internal:6379", TLS: true})
	if err != nil {
		t.Fatal(err)
	}
	if plain.TLSConfig == nil || plain.TLSConfig.MinVersion < 0x0303 {
		t.Fatalf("TLS: true should give a TLS 1.2 or later client: %+v", plain.TLSConfig)
	}
	secure, err := ClientOptions(Options{Address: "rediss://cache.internal:6379"})
	if err != nil {
		t.Fatal(err)
	}
	if secure.TLSConfig == nil {
		t.Fatal("a rediss:// URL implies TLS")
	}
}

func TestClientOptionsTimeouts(t *testing.T) {
	short, err := ClientOptions(Options{Address: "cache.internal:6379"})
	if err != nil {
		t.Fatal(err)
	}
	if short.DialTimeout != 3*time.Second || short.ReadTimeout != 500*time.Millisecond || short.WriteTimeout != 500*time.Millisecond || short.MaxRetries != 1 {
		t.Fatalf("defaults: %+v", short)
	}
	// A timeout under the default does not lower it.
	low, _ := ClientOptions(Options{Address: "cache.internal:6379", Timeout: 100 * time.Millisecond})
	if low.ReadTimeout != 500*time.Millisecond {
		t.Fatalf("a timeout of 100ms lowered the read timeout to %s", low.ReadTimeout)
	}
	long, _ := ClientOptions(Options{Address: "cache.internal:6379", Timeout: 2 * time.Second})
	if long.ReadTimeout != 2*time.Second || long.WriteTimeout != 2*time.Second {
		t.Fatalf("a timeout of 2s: read %s, write %s", long.ReadTimeout, long.WriteTimeout)
	}
}

func TestRedactHidesTheCredentialsOfAURL(t *testing.T) {
	for in, want := range map[string]string{
		"redis://user:secret@cache.internal:6379/0": "redis://***@cache.internal:6379/0",
		"rediss://:secret@cache.internal:6379":      "rediss://***@cache.internal:6379",
		"redis://cache.internal:6379/0":             "redis://cache.internal:6379/0",
		"cache.internal:6379":                       "cache.internal:6379",
		"":                                          "",
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConnectPingsTheServer(t *testing.T) {
	srv := miniredis.RunT(t)
	client, err := Connect(context.Background(), Options{Address: srv.Addr()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Set(context.Background(), "k", "v", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if got, _ := srv.Get("k"); got != "v" {
		t.Fatalf("the client does not talk to the server: %q", got)
	}
}

func TestConnectNamesTheServerWithoutItsPassword(t *testing.T) {
	srv := miniredis.RunT(t)
	addr := "redis://user:hunter2@" + srv.Addr() + "/0"
	srv.Close() // nothing listens any more

	_, err := Connect(context.Background(), Options{Address: addr})
	if err == nil {
		t.Fatal("connected to a server that is gone")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("the password is in the error: %v", err)
	}
	if !strings.Contains(err.Error(), "connect to redis://***@") {
		t.Fatalf("the error should name the server: %v", err)
	}
}

func TestConnectWithABadAddress(t *testing.T) {
	if _, err := Connect(context.Background(), Options{}); err == nil {
		t.Fatal("no address and no error")
	}
}
