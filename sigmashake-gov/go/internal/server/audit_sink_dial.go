package server

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

var errAuditSinkBlockedAddr = errors.New("sink address is blocked (link-local / cloud-metadata)")

var auditSinkMetadataV6 = netip.MustParseAddr("fd00:ec2::254")

func auditSinkAddrBlocked(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLinkLocalUnicast() || ip == auditSinkMetadataV6
}

func auditSinkDialControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return errAuditSinkBlockedAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return errAuditSinkBlockedAddr
	}
	if auditSinkAddrBlocked(ip) {
		return errAuditSinkBlockedAddr
	}
	return nil
}

func auditSinkTransport() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.DialContext = (&net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   auditSinkDialControl,
	}).DialContext
	return tr
}
