package email

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"math"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultIMAPTimeout  = 20 * time.Second
	defaultMaxMessages  = 25
	hardMaxMessages     = 50
	maxIMAPMessageBytes = 512 << 10 // 512 KiB
	maxIMAPLineBytes    = 64 << 10  // 64 KiB
)

var (
	reIMAPExists  = regexp.MustCompile(`^\*\s+(\d+)\s+EXISTS`)
	reIMAPLiteral = regexp.MustCompile(`\{(\d+)\}\r?\n$`)
	reIMAPUID     = regexp.MustCompile(`(?i)\bUID\s+(\d+)\b`)
)

// IMAPConfig holds read-only IMAP connection and incremental sync parameters.
type IMAPConfig struct {
	Host               string
	Port               int
	UseTLS             bool
	StartTLS           bool
	Username           string
	Password           string
	Folder             string
	LookbackDays       int
	LastUID            uint32
	MaxMessages        int
	Timeout            time.Duration
	InsecureSkipVerify bool // test-only; never exposed via API/UI
}

// ValidateIMAPHost ensures IMAP host, port, and folder cannot inject protocol commands.
func ValidateIMAPHost(host string, port int) error {
	h := strings.TrimSpace(host)
	if h == "" {
		return fmt.Errorf("IMAP host is required")
	}
	if strings.ContainsAny(h, " \t\r\n/:?#") {
		return fmt.Errorf("invalid IMAP host")
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("IMAP port must be between 1 and 65535")
	}
	return nil
}

func validateIMAPConfig(cfg IMAPConfig) (IMAPConfig, error) {
	cfg.Host = strings.TrimSpace(cfg.Host)
	if cfg.Port <= 0 {
		cfg.Port = 993
	}
	if err := ValidateIMAPHost(cfg.Host, cfg.Port); err != nil {
		return cfg, err
	}
	if strings.ContainsAny(cfg.Username, "\r\n") || strings.ContainsAny(cfg.Password, "\r\n") {
		return cfg, fmt.Errorf("IMAP credentials must not contain newlines")
	}
	if strings.TrimSpace(cfg.Username) == "" {
		return cfg, fmt.Errorf("IMAP username is required")
	}
	cfg.Folder = strings.TrimSpace(cfg.Folder)
	if cfg.Folder == "" {
		cfg.Folder = "INBOX"
	}
	if strings.ContainsAny(cfg.Folder, "\r\n") {
		return cfg, fmt.Errorf("IMAP folder must not contain newlines")
	}
	if cfg.LookbackDays <= 0 {
		cfg.LookbackDays = 7
	}
	if cfg.MaxMessages <= 0 {
		cfg.MaxMessages = defaultMaxMessages
	}
	if cfg.MaxMessages > hardMaxMessages {
		cfg.MaxMessages = hardMaxMessages
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultIMAPTimeout
	}
	return cfg, nil
}

func quoteIMAPString(s string) string {
	esc := strings.ReplaceAll(s, `\`, `\\`)
	esc = strings.ReplaceAll(esc, `"`, `\"`)
	return `"` + esc + `"`
}

type imapClient struct {
	ctx     context.Context
	timeout time.Duration
	conn    net.Conn
	reader  *bufio.Reader
	seq     int
	secrets []string
}

func (c *imapClient) close() {
	if c.conn != nil {
		_ = c.conn.Close()
	}
}

func (c *imapClient) nextTag() string {
	c.seq++
	return fmt.Sprintf("A%04d", c.seq)
}

func (c *imapClient) refreshDeadline() {
	if c.conn == nil {
		return
	}
	dl := time.Now().Add(c.timeout)
	if c.ctx != nil {
		if ctxDL, ok := c.ctx.Deadline(); ok && ctxDL.Before(dl) {
			dl = ctxDL
		}
	}
	_ = c.conn.SetDeadline(dl)
}

func (c *imapClient) redact(s string) string {
	for _, sec := range c.secrets {
		if len(sec) >= 4 {
			s = strings.ReplaceAll(s, sec, "[REDACTED]")
		}
	}
	return s
}

func (c *imapClient) readLine() (string, error) {
	var buf []byte
	for {
		frag, err := c.reader.ReadSlice('\n')
		if len(buf)+len(frag) > maxIMAPLineBytes {
			return "", fmt.Errorf("IMAP response line exceeded %d bytes", maxIMAPLineBytes)
		}
		buf = append(buf, frag...)
		if err == nil {
			return string(buf), nil
		}
		if err != bufio.ErrBufferFull {
			return "", err
		}
	}
}

func (c *imapClient) sendCmd(cmd string) (string, []string, [][]byte, error) {
	c.refreshDeadline()
	tag := c.nextTag()
	if _, err := fmt.Fprintf(c.conn, "%s %s\r\n", tag, cmd); err != nil {
		return tag, nil, nil, err
	}
	var lines []string
	var literals [][]byte
	for {
		line, err := c.readLine()
		if err != nil {
			return tag, lines, literals, err
		}
		if m := reIMAPLiteral.FindStringSubmatch(line); len(m) == 2 {
			n, err := strconv.Atoi(m[1])
			if err != nil || n < 0 || n > 16<<20 {
				return tag, lines, literals, fmt.Errorf("IMAP literal too large: %s bytes", m[1])
			}
			if n <= maxIMAPMessageBytes {
				buf := make([]byte, n)
				if _, err := io.ReadFull(c.reader, buf); err != nil {
					return tag, lines, literals, err
				}
				literals = append(literals, buf)
			} else {
				if _, err := io.CopyN(io.Discard, c.reader, int64(n)); err != nil {
					return tag, lines, literals, err
				}
				literals = append(literals, nil)
			}
			// Read the closing line fragment (e.g. ")\r\n") after literal bytes.
			tail, err := c.readLine()
			if err != nil {
				return tag, lines, literals, err
			}
			lines = append(lines, strings.TrimRight(line, "\r\n")+" "+strings.TrimRight(tail, "\r\n"))
			continue
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(trimmed, tag+" ") {
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, tag+" "))
			upper := strings.ToUpper(rest)
			if strings.HasPrefix(upper, "OK") {
				return tag, lines, literals, nil
			}
			return tag, lines, literals, fmt.Errorf("IMAP %s failed: %s", strings.SplitN(cmd, " ", 2)[0], c.redact(rest))
		}
		lines = append(lines, trimmed)
	}
}

func dialIMAP(ctx context.Context, cfg IMAPConfig) (*imapClient, error) {
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	dialer := &net.Dialer{Timeout: cfg.Timeout}
	var (
		conn net.Conn
		err  error
	)
	tlsCfg := &tls.Config{
		ServerName:         cfg.Host,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: cfg.InsecureSkipVerify,
	}
	if cfg.UseTLS {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("connect IMAP %s: %w", addr, err)
	}

	var secrets []string
	if cfg.Password != "" {
		secrets = append(secrets, cfg.Password)
	}
	cli := &imapClient{
		ctx:     ctx,
		timeout: cfg.Timeout,
		conn:    conn,
		reader:  bufio.NewReaderSize(conn, 64<<10),
		secrets: secrets,
	}
	cli.refreshDeadline()
	// Read server greeting (* OK ...)
	greeting, err := cli.readLine()
	if err != nil {
		cli.close()
		return nil, fmt.Errorf("read IMAP greeting: %w", err)
	}
	if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(greeting)), "* OK") &&
		!strings.HasPrefix(strings.ToUpper(strings.TrimSpace(greeting)), "* PREAUTH") {
		cli.close()
		return nil, fmt.Errorf("unexpected IMAP greeting: %s", cli.redact(strings.TrimSpace(greeting)))
	}

	if !cfg.UseTLS && cfg.StartTLS {
		if _, _, _, err := cli.sendCmd("STARTTLS"); err != nil {
			cli.close()
			return nil, fmt.Errorf("IMAP STARTTLS: %w", err)
		}
		cli.refreshDeadline()
		tconn := tls.Client(cli.conn, tlsCfg)
		if err := tconn.HandshakeContext(ctx); err != nil {
			cli.close()
			return nil, fmt.Errorf("IMAP TLS handshake: %w", err)
		}
		cli.conn = tconn
		cli.reader = bufio.NewReaderSize(tconn, 64<<10)
	}

	if _, _, _, err := cli.sendCmd(fmt.Sprintf("LOGIN %s %s", quoteIMAPString(cfg.Username), quoteIMAPString(cfg.Password))); err != nil {
		cli.close()
		return nil, err
	}

	// Best-effort RFC 2971 ID for 163/126/QQ Mail compatibility.
	_, _, _, _ = cli.sendCmd(`ID ("name" "RedTeaBill" "version" "1.0")`)
	return cli, nil
}

func examineFolder(cli *imapClient, folder string) (int, error) {
	_, lines, _, err := cli.sendCmd("EXAMINE " + quoteIMAPString(folder))
	if err != nil {
		return 0, err
	}
	exists := 0
	for _, ln := range lines {
		if m := reIMAPExists.FindStringSubmatch(ln); len(m) == 2 {
			exists, _ = strconv.Atoi(m[1])
		}
	}
	return exists, nil
}

// TestConnection verifies IMAP login and read-only folder access, returning EXISTS count.
func TestConnection(ctx context.Context, cfg IMAPConfig) (int, error) {
	cfg, err := validateIMAPConfig(cfg)
	if err != nil {
		return 0, err
	}
	cli, err := dialIMAP(ctx, cfg)
	if err != nil {
		return 0, err
	}
	defer func() {
		_, _, _, _ = cli.sendCmd("LOGOUT")
		cli.close()
	}()
	return examineFolder(cli, cfg.Folder)
}

func parseSearchUIDs(lines []string, minExclusive uint32) []uint32 {
	var uids []uint32
	for _, ln := range lines {
		up := strings.ToUpper(strings.TrimSpace(ln))
		if !strings.HasPrefix(up, "* SEARCH") {
			continue
		}
		rest := strings.TrimSpace(ln[len("* SEARCH"):])
		if rest == "" {
			continue
		}
		for _, tok := range strings.Fields(rest) {
			u, err := strconv.ParseUint(tok, 10, 32)
			if err != nil || u == 0 {
				continue
			}
			// RFC 3501: UID range <n>:* always includes the highest existing UID even if < n.
			if uint32(u) > minExclusive {
				uids = append(uids, uint32(u))
			}
		}
	}
	return uids
}

// FetchMessages retrieves new emails in read-only mode (EXAMINE + BODY.PEEK[]).
// It returns decoded messages and the highest observed UID.
func FetchMessages(ctx context.Context, cfg IMAPConfig) ([]RawMessage, uint32, error) {
	cfg, err := validateIMAPConfig(cfg)
	if err != nil {
		return nil, cfg.LastUID, err
	}
	cli, err := dialIMAP(ctx, cfg)
	if err != nil {
		return nil, cfg.LastUID, err
	}
	defer func() {
		_, _, _, _ = cli.sendCmd("LOGOUT")
		cli.close()
	}()

	if _, err := examineFolder(cli, cfg.Folder); err != nil {
		return nil, cfg.LastUID, err
	}

	if cfg.LastUID == math.MaxUint32 {
		return nil, cfg.LastUID, nil
	}

	var searchCmd string
	if cfg.LastUID > 0 {
		searchCmd = fmt.Sprintf("UID SEARCH UID %d:*", cfg.LastUID+1)
	} else {
		since := time.Now().UTC().AddDate(0, 0, -cfg.LookbackDays).Format("02-Jan-2006")
		searchCmd = "UID SEARCH SINCE " + since
	}
	_, searchLines, _, err := cli.sendCmd(searchCmd)
	if err != nil {
		return nil, cfg.LastUID, err
	}
	uids := parseSearchUIDs(searchLines, cfg.LastUID)
	if len(uids) == 0 {
		return nil, cfg.LastUID, nil
	}
	if len(uids) > cfg.MaxMessages {
		uids = uids[:cfg.MaxMessages]
	}

	maxUID := cfg.LastUID
	msgs := make([]RawMessage, 0, len(uids))
	var fetchErr error
	for _, uid := range uids {
		_, fetchLines, literals, err := cli.sendCmd(fmt.Sprintf("UID FETCH %d (UID BODY.PEEK[])", uid))
		if err != nil {
			fetchErr = err
			break
		}
		if uid > maxUID {
			maxUID = uid
		}
		if len(literals) == 0 || len(literals[0]) == 0 {
			continue
		}
		gotUID := uid
		for _, ln := range fetchLines {
			if m := reIMAPUID.FindStringSubmatch(ln); len(m) == 2 {
				if parsedU, pErr := strconv.ParseUint(m[1], 10, 32); pErr == nil && parsedU > 0 {
					gotUID = uint32(parsedU)
					if gotUID > maxUID {
						maxUID = gotUID
					}
				}
			}
		}
		rm, err := ParseRawEmail(literals[0])
		if err != nil {
			continue
		}
		rm.UID = gotUID
		msgs = append(msgs, rm)
	}
	return msgs, maxUID, fetchErr
}
