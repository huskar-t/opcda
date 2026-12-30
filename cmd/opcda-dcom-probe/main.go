// Command opcda-dcom-probe probes a DCOM resolver or reads from an OPC server.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/huskar-t/opcda/internal/dcom"
	"github.com/huskar-t/opcda/internal/dcom/auth"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("opcda-dcom-probe", flag.ContinueOnError)
	flags.SetOutput(stderr)
	host := flags.String("host", "", "DCOM resolver host name or IP address")
	port := flags.Int("port", 135, "DCOM resolver TCP port")
	timeout := flags.Duration("timeout", 10*time.Second, "timeout for the entire probe")
	clsidText := flags.String("clsid", "", "OPC server CLSID for an authenticated check")
	var items itemFlags
	flags.Var(&items, "item", "read this OPC item from the device (repeatable)")
	domain := flags.String("domain", "", "NTLM domain or remote computer name")
	user := flags.String("user", "", "NTLM user name")
	passwordFile := flags.String("password-file", "", "file containing the NTLM password")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	name := strings.TrimSpace(*host)
	if name == "" {
		return errors.New("-host is required")
	}
	if strings.ContainsAny(name, ":[]") {
		if _, err := netip.ParseAddr(name); err != nil {
			return errors.New("-host must be a host name or IP address without a port or brackets")
		}
	}
	if *port < 1 || *port > 65535 {
		return errors.New("-port must be in the range 1–65535")
	}
	if *timeout <= 0 {
		return errors.New("-timeout must be positive")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	address := net.JoinHostPort(name, strconv.Itoa(*port))
	var result interface{}
	if len(items) > 0 || *clsidText != "" || *domain != "" || *user != "" || *passwordFile != "" {
		if *clsidText == "" || *domain == "" || *user == "" || *passwordFile == "" {
			return errors.New("authenticated check requires -clsid, -domain, -user and -password-file")
		}
		clsid, err := parseCLSID(*clsidText)
		if err != nil {
			return err
		}
		password, err := readPassword(*passwordFile)
		if err != nil {
			return err
		}
		credentials := auth.Credentials{Domain: *domain, User: *user, Password: password}
		if len(items) == 0 {
			result, err = dcom.CheckServer(ctx, address, clsid, credentials)
		} else {
			result, err = dcom.ReadItems(ctx, address, clsid, credentials, dcom.ReadDevice, items)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", address, err)
		}
	} else {
		probe, err := dcom.Probe(ctx, address)
		if err != nil {
			return fmt.Errorf("%s: %w", address, err)
		}
		result = probe
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}

type itemFlags []string

func (f *itemFlags) String() string { return strings.Join(*f, ", ") }

func (f *itemFlags) Set(item string) error {
	if len(*f) == 64 {
		return errors.New("at most 64 items can be read")
	}
	*f = append(*f, item)
	return nil
}

func parseCLSID(text string) (id [16]byte, err error) {
	bad := errors.New("invalid OPC server CLSID")
	if len(text) == 38 && text[0] == '{' && text[37] == '}' {
		text = text[1:37]
	}
	if len(text) != 36 || text[8] != '-' || text[13] != '-' || text[18] != '-' || text[23] != '-' {
		return id, bad
	}
	b, err := hex.DecodeString(strings.ReplaceAll(text, "-", ""))
	if err != nil || len(b) != 16 || [16]byte(b) == id {
		return id, bad
	}
	copy(id[:], b)
	id[0], id[1], id[2], id[3] = id[3], id[2], id[1], id[0]
	id[4], id[5] = id[5], id[4]
	id[6], id[7] = id[7], id[6]
	return id, nil
}

func readPassword(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1027))
	if err != nil {
		return "", err
	}
	text := strings.TrimSuffix(string(data), "\n")
	text = strings.TrimSuffix(text, "\r")
	if text == "" || len(text) > 1024 || strings.ContainsAny(text, "\r\n") {
		return "", errors.New("password file must contain one nonempty password")
	}
	return text, nil
}
