package loopback

import (
	"errors"
	"net"
	"net/url"
	"syscall"
)

func Base(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	switch {
	case u.Scheme != "http", u.User != nil, u.RawQuery != "", u.Fragment != "":
		return nil, errors.New("must be a plain http URL")
	case u.Path != "" && u.Path != "/":
		return nil, errors.New("must have no path")
	case host != "127.0.0.1" && host != "localhost":
		return nil, errors.New("is not loopback")
	}
	return u, nil
}

func Control(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return errors.New("address is not loopback")
	}
	return nil
}
