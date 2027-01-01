package email

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// server speaks just enough SMTP over TLS, with a certificate for example.com
// and 127.0.0.1, and gives back the password it was sent and the message.
func server(t *testing.T, tlsFirst bool) (port int, roots *x509.CertPool, got chan string) {
	t.Helper()
	web := httptest.NewTLSServer(nil)
	t.Cleanup(web.Close)
	roots = x509.NewCertPool()
	roots.AddCert(web.Certificate())
	secure := &tls.Config{Certificates: web.TLS.Certificates}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got = make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		encrypted := tlsFirst
		if tlsFirst {
			c = tls.Server(c, secure)
		}
		r, seen := bufio.NewReader(c), ""
		fmt.Fprint(c, "220 ready\r\n")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			switch word := strings.ToUpper(strings.Fields(line + " .")[0]); {
			case word == "EHLO" && encrypted:
				fmt.Fprint(c, "250-hello\r\n250 AUTH PLAIN\r\n")
			case word == "EHLO":
				fmt.Fprint(c, "250-hello\r\n250 STARTTLS\r\n")
			case word == "STARTTLS":
				fmt.Fprint(c, "220 go\r\n")
				c, encrypted = tls.Server(c, secure), true
				r = bufio.NewReader(c)
			case word == "AUTH":
				seen = "signed in, "
				fmt.Fprint(c, "235 ok\r\n")
			case word == "DATA":
				fmt.Fprint(c, "354 go\r\n")
				for line != ".\r\n" {
					if line, err = r.ReadString('\n'); err != nil {
						return
					}
					seen += line
				}
				got <- seen
				fmt.Fprint(c, "250 ok\r\n")
			default:
				fmt.Fprint(c, "250 ok\r\n")
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, roots, got
}

func TestSendsOverStartTLSAndOverTLS(t *testing.T) {
	for name, tlsFirst := range map[string]bool{"STARTTLS": false, "TLS from the start": true} {
		t.Run(name, func(t *testing.T) {
			port, roots, got := server(t, tlsFirst)
			s := &SMTPSender{Host: "127.0.0.1", Port: port, Username: "garden", Password: "made-up", From: "a@example.com", Timeout: 5 * time.Second, roots: roots, tlsFirst: tlsFirst}
			if err := s.Send(context.Background(), Message{To: "b@example.com", Subject: "Hi", Text: "Water the basil"}); err != nil {
				t.Fatal(err)
			}
			if text := <-got; !strings.HasPrefix(text, "signed in, ") || !strings.Contains(text, "Water the basil") {
				t.Fatalf("server got %q", text)
			}
		})
	}
}

func TestRefusesACertificateNobodyVouchesFor(t *testing.T) {
	port, _, _ := server(t, false)
	err := (&SMTPSender{Host: "127.0.0.1", Port: port, Username: "garden", Password: "made-up", Timeout: 5 * time.Second}).Send(context.Background(), Message{To: "b@example.com"})
	var failed *DeliveryError
	if !errors.As(err, &failed) || failed.Code != "dial" || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("err = %v", err)
	}
}

func TestGivesUpOnASilentServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	start := time.Now()
	err = (&SMTPSender{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, Timeout: 200 * time.Millisecond}).Send(context.Background(), Message{To: "b@example.com"})
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
}
