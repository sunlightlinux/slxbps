package main

import (
	"encoding/binary"
	"net/netip"
	"time"

	"golang.org/x/sys/unix"
)

// socketUID is the user who has the TCP socket on this machine that
// goes from local to remote, both IPv4. TCP itself does not say who is
// at the other end, not on the loopback either; the kernel does, of any
// socket, to anybody who asks for it by its addresses (sock_diag(7),
// what ss(8) reads). ok is false when it does not answer: built without
// it, forbidden in this container, or nobody has that socket any more.
func socketUID(local, remote netip.AddrPort) (uid uint32, ok bool) {
	if !local.Addr().Is4() || !remote.Addr().Is4() {
		return 0, false
	}
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_SOCK_DIAG)
	if err != nil {
		return 0, false
	}
	defer unix.Close(fd)
	wait := unix.NsecToTimeval(int64(time.Second))
	unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &wait)
	// struct nlmsghdr, then struct inet_diag_req_v2: numbers in the
	// order of the machine, ports and addresses in that of the network.
	const (
		header = 16
		id     = 8 // where the inet_diag_sockid is in the request
		size   = header + 56
	)
	req := make([]byte, size)
	order := binary.NativeEndian
	order.PutUint32(req[0:], size)
	order.PutUint16(req[4:], unix.SOCK_DIAG_BY_FAMILY)
	order.PutUint16(req[6:], unix.NLM_F_REQUEST)
	body := req[header:]
	body[0], body[1] = unix.AF_INET, unix.IPPROTO_TCP
	order.PutUint32(body[4:], ^uint32(0)) // in any state
	binary.BigEndian.PutUint16(body[id:], local.Port())
	binary.BigEndian.PutUint16(body[id+2:], remote.Port())
	src, dst := local.Addr().As4(), remote.Addr().As4()
	copy(body[id+4:], src[:])
	copy(body[id+20:], dst[:])
	order.PutUint64(body[id+40:], ^uint64(0)) // no cookie
	if err := unix.Sendto(fd, req, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return 0, false
	}
	buf := make([]byte, 4096)
	n, from, err := unix.Recvfrom(fd, buf, 0)
	// Another process may send to this socket too; the kernel is 0.
	if sender, ok := from.(*unix.SockaddrNetlink); err != nil || !ok || sender.Pid != 0 {
		return 0, false
	}
	// struct inet_diag_msg: the sockid is at 4, the user at 64 and the
	// inode at 68.
	if n < header+72 || order.Uint16(buf[4:]) != unix.SOCK_DIAG_BY_FAMILY {
		return 0, false
	}
	msg := buf[header:n]
	// Where there is no such connection the kernel gives what listens
	// at local, if anything does. A socket that was closed has no inode,
	// and root for its user, whoever had it.
	if binary.BigEndian.Uint16(msg[4:]) != local.Port() || binary.BigEndian.Uint16(msg[6:]) != remote.Port() || order.Uint32(msg[68:]) == 0 {
		return 0, false
	}
	return order.Uint32(msg[64:]), true
}
