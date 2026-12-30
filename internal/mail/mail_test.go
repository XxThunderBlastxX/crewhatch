package mail

import (
	"crypto/x509"
	"encoding/base64"
	"net"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/crewhatch/crewhatch/e2e/pretend"
)

func TestMailIsOnlySentSafely(t *testing.T) {
	web := httptest.NewTLSServer(nil) // lends its certificate, for 127.0.0.1
	defer web.Close()
	run := func(m *pretend.Mail) string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go m.Serve(l)
		return l.Addr().String()
	}
	box := &pretend.Mail{TLS: web.TLS, Auth: base64.StdEncoding.EncodeToString([]byte("\x00me\x00a secret"))}
	s := Server{Host: run(box), User: "me", Password: "a secret", From: "Crewhatch <crew@example.com>"}
	send := func(s Server) error { return s.Send(t.Context(), "asha@example.com", "Hello", "One\n.two\n") }

	if err := send(s); err == nil {
		t.Fatal("trusted a certificate from nobody")
	}
	s.roots = x509.NewCertPool()
	s.roots.AddCert(web.Certificate())
	if err := send(s); err != nil {
		t.Fatal(err)
	}
	got := box.Inbox()
	if len(got) != 1 || !strings.Contains(got[0], "To: <asha@example.com>\r\n") || !strings.HasSuffix(got[0], "\r\n\r\nOne\r\n.two\r\n") {
		t.Fatalf("got %q", got)
	}
	s.Password = "wrong"
	if err := send(s); err == nil {
		t.Fatal("a wrong password went unnoticed")
	}
	if err := s.Send(t.Context(), "a@example.com>\r\nRCPT TO:<b@example.com", "Hello", "x"); err == nil {
		t.Fatal("an address could add commands")
	}

	open := &pretend.Mail{}
	_, port, _ := net.SplitHostPort(run(open))
	// The dot makes it a name that isn't known to be this computer.
	err := send(Server{Host: "localhost.:" + port, From: "crew@example.com"})
	if err == nil || !strings.Contains(err.Error(), "encryption") || len(open.Inbox()) != 0 {
		t.Fatalf("sent a link that others could read: %v", err)
	}
}
