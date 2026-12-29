package email

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"math"
	"net"
	"strings"
	"testing"
	"time"
)

func TestParseRawEmailMultipartAndRFC2047(t *testing.T) {
	subjEncoded := "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte("Hetzner 账单通知 #INV-99")) + "?="
	raw := strings.Join([]string{
		"From: Hetzner Billing <billing@hetzner.com>",
		"Subject: " + subjEncoded,
		"Message-ID: <inv-99@hetzner.com>",
		"Date: Mon, 29 Dec 2026 09:00:00 +0000",
		"MIME-Version: 1.0",
		`Content-Type: multipart/alternative; boundary="bnd123"`,
		"",
		"--bnd123",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: quoted-printable",
		"",
		"Invoice INV-99 amount EUR 4.51 due 2027-01-05.=20Thank you.",
		"--bnd123",
		"Content-Type: text/html; charset=utf-8",
		"",
		"<html><script>alert(1)</script><body><p>HTML fallback</p></body></html>",
		"--bnd123--",
	}, "\r\n")

	msg, err := ParseRawEmail([]byte(raw))
	if err != nil {
		t.Fatalf("ParseRawEmail: %v", err)
	}
	if msg.MessageID != "<inv-99@hetzner.com>" {
		t.Fatalf("unexpected MessageID: %q", msg.MessageID)
	}
	if msg.Subject != "Hetzner 账单通知 #INV-99" {
		t.Fatalf("unexpected Subject: %q", msg.Subject)
	}
	if !strings.Contains(msg.TextBody, "EUR 4.51") || strings.Contains(msg.TextBody, "alert(1)") {
		t.Fatalf("unexpected TextBody: %q", msg.TextBody)
	}
}

func TestIsLikelyBillingEmail(t *testing.T) {
	if !IsLikelyBillingEmail("billing@hetzner.com", "Invoice #123", "Amount due 4.51 EUR", "") {
		t.Fatal("expected billing invoice to pass filter")
	}
	if !IsLikelyBillingEmail("noreply@vendor.io", "订单确认", "支付成功", "") {
		t.Fatal("expected Chinese billing email to pass filter")
	}
	if !IsLikelyBillingEmail("finance@custom.org", "Monthly Note", "Hello", "custom.org") {
		t.Fatal("expected sender filter match to pass")
	}
	if IsLikelyBillingEmail("newsletter@blog.com", "Weekly Digest", "New articles today", "") {
		t.Fatal("expected newsletter to be filtered out")
	}
	if IsLikelyBillingEmail("mailer-daemon@mx.example.com", "Undeliverable: Invoice", "bounce", "") {
		t.Fatal("expected bounce email to be filtered out")
	}
	if IsLikelyBillingEmail("mailer-daemon@custom.org", "Undeliverable: Invoice", "bounce", "custom.org") {
		t.Fatal("expected bounce email to stay filtered out even when matching senderFilter")
	}
	if IsLikelyBillingEmail("finance@custom.org", "Mail delivery failed: Invoice", "bounce", "custom.org") {
		t.Fatal("expected bounce subject to stay filtered out even when matching senderFilter")
	}
}

func startMockIMAPServer(t *testing.T, msgs map[uint32]string, sawExamine *bool, sawPeek *bool) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock imap: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				_, _ = fmt.Fprintf(c, "* OK Mock IMAP4rev1 ready\r\n")
				rd := bufio.NewReader(c)
				for {
					line, err := rd.ReadString('\n')
					if err != nil {
						return
					}
					parts := strings.SplitN(strings.TrimSpace(line), " ", 3)
					if len(parts) < 2 {
						continue
					}
					tag, cmd := parts[0], strings.ToUpper(parts[1])
					arg := ""
					if len(parts) == 3 {
						arg = parts[2]
					}
					switch cmd {
					case "LOGIN":
						_, _ = fmt.Fprintf(c, "%s OK LOGIN completed\r\n", tag)
					case "ID":
						_, _ = fmt.Fprintf(c, "* ID (\"name\" \"MockIMAP\")\r\n%s OK ID completed\r\n", tag)
					case "EXAMINE":
						if sawExamine != nil {
							*sawExamine = true
						}
						_, _ = fmt.Fprintf(c, "* %d EXISTS\r\n%s OK [READ-ONLY] EXAMINE completed\r\n", len(msgs), tag)
					case "UID":
						up := strings.ToUpper(arg)
						if strings.HasPrefix(up, "SEARCH") {
							// Simulate RFC 3501 returning highest UID (10) even if client asked for 11:*
							_, _ = fmt.Fprintf(c, "* SEARCH 10 12\r\n%s OK UID SEARCH completed\r\n", tag)
						} else if strings.HasPrefix(up, "FETCH") {
							if strings.Contains(up, "BODY.PEEK[]") && sawPeek != nil {
								*sawPeek = true
							}
							var target uint32
							_, _ = fmt.Sscanf(arg, "FETCH %d", &target)
							if raw, ok := msgs[target]; ok {
								_, _ = fmt.Fprintf(c, "* 1 FETCH (UID %d BODY[] {%d}\r\n%s)\r\n%s OK UID FETCH completed\r\n", target, len(raw), raw, tag)
							} else {
								_, _ = fmt.Fprintf(c, "%s OK UID FETCH completed\r\n", tag)
							}
						}
					case "LOGOUT":
						_, _ = fmt.Fprintf(c, "* BYE logging out\r\n%s OK LOGOUT completed\r\n", tag)
						return
					default:
						_, _ = fmt.Fprintf(c, "%s BAD unknown command\r\n", tag)
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() {
		_ = ln.Close()
		<-done
	}
}

func TestIMAPTestConnectionAndFetchIncrementalUID(t *testing.T) {
	raw12 := strings.Join([]string{
		"From: billing@hetzner.com",
		"Subject: Payment received #INV-12",
		"Message-ID: <m12@hetzner.com>",
		"Date: Mon, 29 Dec 2026 10:00:00 +0000",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Thank you for paying EUR 4.51.",
	}, "\r\n")
	msgs := map[uint32]string{
		10: "From: old@x.com\r\nSubject: Old\r\n\r\nold",
		12: raw12,
	}
	var sawExamine, sawPeek bool
	port, stop := startMockIMAPServer(t, msgs, &sawExamine, &sawPeek)
	defer stop()

	cfg := IMAPConfig{
		Host:     "127.0.0.1",
		Port:     port,
		UseTLS:   false,
		Username: "alice",
		Password: "secret",
		Folder:   "INBOX",
		LastUID:  10,
		Timeout:  5 * time.Second,
	}
	cnt, err := TestConnection(t.Context(), cfg)
	if err != nil || cnt != 2 {
		t.Fatalf("TestConnection got cnt=%d err=%v", cnt, err)
	}
	got, maxUID, err := FetchMessages(t.Context(), cfg)
	if err != nil {
		t.Fatalf("FetchMessages: %v", err)
	}
	if !sawExamine || !sawPeek {
		t.Fatalf("expected read-only EXAMINE (%v) and BODY.PEEK[] (%v)", sawExamine, sawPeek)
	}
	if maxUID != 12 || len(got) != 1 || got[0].UID != 12 || got[0].MessageID != "<m12@hetzner.com>" {
		t.Fatalf("unexpected incremental fetch result: maxUID=%d got=%+v", maxUID, got)
	}

	// MaxUint32 must return cleanly without wrapping UID SEARCH to 0:*
	cfgMax := cfg
	cfgMax.LastUID = math.MaxUint32
	gotMax, maxOut, err := FetchMessages(t.Context(), cfgMax)
	if err != nil || len(gotMax) != 0 || maxOut != math.MaxUint32 {
		t.Fatalf("expected clean no-op at MaxUint32, got len=%d maxUID=%d err=%v", len(gotMax), maxOut, err)
	}
}

func TestIMAPErrorRedactsPasswordAndStopsOnFetchError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = fmt.Fprintf(conn, "* OK Mock\r\n")
		rd := bufio.NewReader(conn)
		line, _ := rd.ReadString('\n')
		tag := strings.SplitN(strings.TrimSpace(line), " ", 2)[0]
		_, _ = fmt.Fprintf(conn, "%s NO bad password supersecretpw\r\n", tag)
	}()

	_, err = TestConnection(t.Context(), IMAPConfig{
		Host:     "127.0.0.1",
		Port:     ln.Addr().(*net.TCPAddr).Port,
		Username: "alice",
		Password: "supersecretpw",
		Timeout:  5 * time.Second,
	})
	if err == nil || strings.Contains(err.Error(), "supersecretpw") || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected redacted password in LOGIN error, got: %v", err)
	}

	// Fail first UID FETCH and verify maxUID is not advanced past it
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen2: %v", err)
	}
	defer func() { _ = ln2.Close() }()
	go func() {
		conn, err := ln2.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = fmt.Fprintf(conn, "* OK Mock\r\n")
		rd := bufio.NewReader(conn)
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			parts := strings.SplitN(strings.TrimSpace(line), " ", 3)
			if len(parts) < 2 {
				continue
			}
			tag, cmd := parts[0], strings.ToUpper(parts[1])
			arg := ""
			if len(parts) == 3 {
				arg = parts[2]
			}
			switch cmd {
			case "LOGIN", "ID", "EXAMINE":
				_, _ = fmt.Fprintf(conn, "%s OK done\r\n", tag)
			case "UID":
				if strings.HasPrefix(strings.ToUpper(arg), "SEARCH") {
					_, _ = fmt.Fprintf(conn, "* SEARCH 11 12\r\n%s OK done\r\n", tag)
				} else {
					_, _ = fmt.Fprintf(conn, "%s NO temporary error\r\n", tag)
				}
			case "LOGOUT":
				_, _ = fmt.Fprintf(conn, "%s OK bye\r\n", tag)
				return
			}
		}
	}()
	msgs, maxUID, err := FetchMessages(t.Context(), IMAPConfig{
		Host:     "127.0.0.1",
		Port:     ln2.Addr().(*net.TCPAddr).Port,
		Username: "alice",
		Password: "secret",
		LastUID:  10,
		Timeout:  5 * time.Second,
	})
	if err == nil || len(msgs) != 0 || maxUID != 10 {
		t.Fatalf("expected error with maxUID remaining 10 on fetch failure, got len=%d maxUID=%d err=%v", len(msgs), maxUID, err)
	}
}
