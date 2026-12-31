package core

import (
	"context"
	"io"
	"net"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

// The lifetime of this local ADB connection is an upper bound on a server
// generation. Device serials and transport numbers can BOTH repeat after EOF.
type adbEpoch struct {
	conn net.Conn
	dead atomic.Bool
}

func trackADB(addr string, wake func()) *adbEpoch {
	c, e := net.DialTimeout("tcp4", addr, 400*time.Millisecond)
	if e != nil {
		return nil
	}
	c.SetDeadline(time.Now().Add(time.Second))
	var reply [4]byte
	_, e = io.WriteString(c, "0012host:track-devices")
	if e == nil {
		_, e = io.ReadFull(c, reply[:])
	}
	if e != nil || string(reply[:]) != "OKAY" {
		c.Close()
		return nil
	}
	c.SetDeadline(time.Time{})
	epoch := &adbEpoch{conn: c}
	go func() {
		// Discard inventory; only devices -l provides our filtered snapshot.
		io.Copy(io.Discard, c)
		epoch.dead.Store(true)
		c.Close()
		wake()
	}()
	return epoch
}

var bootUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
var transportID = regexp.MustCompile("^[1-9][0-9]{0,18}$")

func (t tools) guestID(ctx context.Context, d device) string {
	if !transportID.MatchString(d.Transport) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := outputBound(ctx, 128, t.ADB, d.adbArgs("shell", "cat", "/proc/sys/kernel/random/boot_id")...)
	id := strings.TrimSpace(string(raw))
	if err != nil || !bootUUID.MatchString(id) {
		return ""
	}
	return id
}
func (t tools) sameGuest(ctx context.Context, d device) bool {
	if !d.tracked {
		return !d.retired()
	}
	return bootUUID.MatchString(d.guest) && !d.retired() && t.guestID(ctx, d) == d.guest && !d.retired()
}
func (a *deck) bindADB(ds []device) {
	var online bool
	for _, d := range ds {
		if d.State == "on" {
			online = true
			break
		}
	}
	if !online {
		return
	}
	// Never open a second connection to a remote or unrecognized ADB server.
	if a.adb == nil || a.adb.dead.Load() {
		if os.Getenv("ADB_SERVER_SOCKET") == "" && os.Getenv("ANDROID_ADB_SERVER_ADDRESS") == "" && os.Getenv("ANDROID_ADB_SERVER_PORT") == "" {
			a.adb = trackADB("127.0.0.1:5037", a.requestScan)
		}
	}
	for i := range ds {
		if ds[i].State == "on" {
			ds[i].server = a.adb
			ds[i].tracked = true
		}
	}
}
