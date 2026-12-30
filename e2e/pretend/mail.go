// Package pretend stands in for a mail server and for Google, so accounts can
// be tested without either.
package pretend

import (
	"bufio"
	"crypto/tls"
	"net"
	"strings"
	"sync"
)

// Mail is a mail server that keeps what it gets.
type Mail struct {
	TLS  *tls.Config // offers encryption when set
	Auth string      // the only login it takes, as AUTH PLAIN sends it
	Got  func(message string)

	mu    sync.Mutex
	inbox []string
}

func (m *Mail) Inbox() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string{}, m.inbox...)
}

func (m *Mail) Serve(l net.Listener) {
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		go m.talk(conn)
	}
}

func (m *Mail) talk(conn net.Conn) {
	defer func() { conn.Close() }()
	r := bufio.NewReader(conn)
	say := func(s string) { conn.Write([]byte(s + "\r\n")) }
	safe, known := false, m.Auth == ""
	say("220 pretend")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		switch word, rest, _ := strings.Cut(line, " "); strings.ToUpper(word) {
		case "EHLO", "HELO":
			if m.TLS != nil && !safe {
				say("250-pretend\r\n250 STARTTLS")
			} else {
				say("250-pretend\r\n250 AUTH PLAIN")
			}
		case "STARTTLS":
			say("220 go ahead")
			conn = tls.Server(conn, m.TLS)
			r, safe = bufio.NewReader(conn), true
		case "AUTH":
			if known = rest == "PLAIN "+m.Auth; known {
				say("235 welcome")
			} else {
				say("535 wrong login")
			}
		case "MAIL", "RCPT":
			if known {
				say("250 ok")
			} else {
				say("530 sign in first")
			}
		case "DATA":
			say("354 go on")
			var b strings.Builder
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if line == ".\r\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(line, "."))
			}
			m.mu.Lock()
			m.inbox = append(m.inbox, b.String())
			m.mu.Unlock()
			if m.Got != nil {
				m.Got(b.String())
			}
			say("250 kept")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("502 unknown")
		}
	}
}
