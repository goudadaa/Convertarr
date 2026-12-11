package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	DiscoverMagic   = "CONVERTARR_DISCOVER_V1"
	ControllerMagic = "CONVERTARR_CONTROLLER_V1"
	DefaultUDPPort  = 8091
)

type discoverPacket struct {
	Magic string `json:"magic"`
}

type controllerPacket struct {
	Magic string `json:"magic"`
	URL   string `json:"url"`
}

// DetectLANIP returns the best non-loopback IPv4 LAN address on the host,
// probing the primary outbound route first, then preferring physical RFC1918
// interfaces over virtual/container bridges, and falling back to 127.0.0.1.
func DetectLANIP() string {
	if conn, err := net.Dial("udp4", "1.1.1.1:80"); err == nil {
		defer conn.Close()
		if udpAddr, ok := conn.LocalAddr().(*net.UDPAddr); ok && udpAddr.IP != nil {
			if ip4 := udpAddr.IP.To4(); ip4 != nil && !ip4.IsLoopback() && !ip4.IsLinkLocalUnicast() {
				return ip4.String()
			}
		}
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}

	var virtualPrivate string
	var fallback string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		isVirtual := isVirtualInterfaceName(iface.Name)
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			if isPrivateIPv4(ip4) {
				if !isVirtual {
					return ip4.String()
				}
				if virtualPrivate == "" {
					virtualPrivate = ip4.String()
				}
			} else if fallback == "" {
				fallback = ip4.String()
			}
		}
	}
	if virtualPrivate != "" {
		return virtualPrivate
	}
	if fallback != "" {
		return fallback
	}
	return "127.0.0.1"
}

func isVirtualInterfaceName(name string) bool {
	lower := strings.ToLower(name)
	for _, prefix := range []string{"docker", "br-", "veth", "virbr", "cni", "flannel", "podman"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func isPrivateIPv4(ip net.IP) bool {
	if ip[0] == 10 {
		return true
	}
	if ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31 {
		return true
	}
	if ip[0] == 192 && ip[1] == 168 {
		return true
	}
	return false
}

func bestIPForPeer(peerIP net.IP) string {
	if peerIP != nil && peerIP.IsLoopback() {
		return "127.0.0.1"
	}
	ifaces, err := net.Interfaces()
	if err == nil && peerIP != nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, addr := range addrs {
				ipNet, ok := addr.(*net.IPNet)
				if !ok || ipNet.IP == nil || ipNet.IP.To4() == nil {
					continue
				}
				if ipNet.Contains(peerIP) {
					return ipNet.IP.To4().String()
				}
			}
		}
	}
	return DetectLANIP()
}

// ServeResponder listens on UDP :udpPort and answers Convertarr LAN discovery probes
// with the Controller's reachable HTTP URL.
func ServeResponder(ctx context.Context, udpPort int, httpPort int) error {
	if udpPort <= 0 || httpPort <= 0 {
		return nil
	}

	pc, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", udpPort))
	if err != nil {
		return fmt.Errorf("listen udp4 :%d: %w", udpPort, err)
	}
	defer pc.Close()

	go func() {
		<-ctx.Done()
		_ = pc.Close()
	}()

	buf := make([]byte, 1024)
	for {
		n, addr, err := pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}

		var pkt discoverPacket
		if err := json.Unmarshal(buf[:n], &pkt); err != nil || pkt.Magic != DiscoverMagic {
			continue
		}

		var peerIP net.IP
		if udpAddr, ok := addr.(*net.UDPAddr); ok {
			peerIP = udpAddr.IP
		}
		hostIP := bestIPForPeer(peerIP)
		reply, _ := json.Marshal(controllerPacket{
			Magic: ControllerMagic,
			URL:   fmt.Sprintf("http://%s:%d", hostIP, httpPort),
		})
		_, _ = pc.WriteTo(reply, addr)
	}
}

// DiscoverController broadcasts UDP discovery probes on udpPort and returns the first
// Controller URL that responds. Optionally probes fallbackHealthURLs (e.g. localhost) if UDP
// broadcast is filtered locally.
func DiscoverController(ctx context.Context, udpPort int, timeout time.Duration, fallbackHealthURLs ...string) (string, error) {
	if udpPort <= 0 {
		udpPort = DefaultUDPPort
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	pc, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return "", fmt.Errorf("open udp socket: %w", err)
	}
	defer pc.Close()

	go func() {
		<-probeCtx.Done()
		_ = pc.Close()
	}()

	payload, _ := json.Marshal(discoverPacket{Magic: DiscoverMagic})
	targets := broadcastTargets(udpPort)

	sendProbes := func() {
		for _, target := range targets {
			_, _ = pc.WriteTo(payload, target)
		}
	}

	resultCh := make(chan string, 1)
	go func() {
		buf := make([]byte, 1024)
		for {
			n, _, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var pkt controllerPacket
			if err := json.Unmarshal(buf[:n], &pkt); err == nil && pkt.Magic == ControllerMagic && pkt.URL != "" {
				select {
				case resultCh <- strings.TrimRight(pkt.URL, "/"):
				default:
				}
				return
			}
		}
	}()

	sendProbes()
	ticker := time.NewTicker(1200 * time.Millisecond)
	defer ticker.Stop()

	checks := 0
	for {
		select {
		case u := <-resultCh:
			return u, nil
		case <-probeCtx.Done():
			if errors.Is(probeCtx.Err(), context.Canceled) && ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("controller discovery timed out after %s", timeout)
		case <-ticker.C:
			checks++
			if checks == 1 && len(fallbackHealthURLs) > 0 {
				if u, ok := probeFallbackURLs(probeCtx, fallbackHealthURLs); ok {
					return u, nil
				}
			}
			sendProbes()
		}
	}
}

func probeFallbackURLs(ctx context.Context, urls []string) (string, bool) {
	client := &http.Client{Timeout: 800 * time.Millisecond}
	for _, base := range urls {
		base = strings.TrimRight(base, "/")
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/health", nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return base, true
		}
	}
	return "", false
}

func broadcastTargets(port int) []*net.UDPAddr {
	seen := make(map[string]struct{})
	var addrs []*net.UDPAddr
	add := func(ip net.IP) {
		if ip == nil {
			return
		}
		ip4 := ip.To4()
		if ip4 == nil {
			return
		}
		k := ip4.String()
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		addrs = append(addrs, &net.UDPAddr{IP: ip4, Port: port})
	}

	add(net.IPv4bcast)
	add(net.IPv4(127, 0, 0, 1))

	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			ifAddrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range ifAddrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok || ipNet.IP == nil {
					continue
				}
				ip4 := ipNet.IP.To4()
				if ip4 == nil || len(ipNet.Mask) != 4 {
					continue
				}
				bcast := make(net.IP, 4)
				for i := 0; i < 4; i++ {
					bcast[i] = ip4[i] | ^ipNet.Mask[i]
				}
				add(bcast)
			}
		}
	}
	return addrs
}
