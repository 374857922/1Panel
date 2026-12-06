package adminapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/monitor"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/ssh"
)

const panelAgentServiceUnit = `[Unit]
Description=1Panel Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/1panel-agent
Restart=always
RestartSec=5
LimitNOFILE=1048576
LimitNPROC=1048576

[Install]
WantedBy=multi-user.target
`

const minimalTarget1pctl = `#!/bin/sh
# 1Panel Agent minimal control config (provisioned by Fleet SSH enroll)
BASE_DIR=/opt
ORIGINAL_PORT=9999
ORIGINAL_VERSION=v9.9.9
LANGUAGE=zh
PANEL_EDITION=cn

case "${1:-}" in
    status) systemctl status 1panel-agent.service fleet-agent.service --no-pager ;;
    start) systemctl start 1panel-agent.service fleet-agent.service ;;
    stop) systemctl stop fleet-agent.service 1panel-agent.service ;;
    restart) systemctl restart 1panel-agent.service fleet-agent.service ;;
    version) echo "$ORIGINAL_VERSION" ;;
    *) echo "Usage: 1pctl {status|start|stop|restart|version}"; exit 1 ;;
esac
`

const fleetAgentServiceUnit = `[Unit]
Description=1Panel Fleet Agent
Documentation=https://github.com/374857922/1Panel/tree/feat/fleet-multi-node/docs/fleet
Wants=network-online.target
After=network-online.target 1panel-agent.service
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
Type=simple
User=root
Group=root
UMask=0077
ExecStartPre=/bin/sh -c 'test -S /etc/1panel/agent.sock'
ExecStart=/usr/local/sbin/fleet-agent -dir /etc/1panel/fleet-agent -panel-proxy -update-pubkey-file /etc/1panel/fleet-agent/update.pub -update-binary /usr/local/sbin/fleet-agent serve
Restart=always
RestartSec=5s
TimeoutStartSec=30s
TimeoutStopSec=15s
KillSignal=SIGTERM
NoNewPrivileges=true
CapabilityBoundingSet=
AmbientCapabilities=
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
ProtectControlGroups=true
ProtectClock=true
RestrictSUIDSGID=true
LockPersonality=true
MemoryDenyWriteExecute=true
RestrictRealtime=true
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
SystemCallArchitectures=native
ReadOnlyPaths=/etc/1panel/fleet-agent
ReadWritePaths=/usr/local/sbin

[Install]
WantedBy=multi-user.target
`

type sshEnrollRequest struct {
	Name          string `json:"name"`
	Endpoint      string `json:"endpoint"`
	SSHHost       string `json:"sshHost"`
	SSHPort       int    `json:"sshPort"`
	SSHUser       string `json:"sshUser"`
	AuthMode      string `json:"authMode"`
	SSHPassword   string `json:"sshPassword"`
	SSHPrivateKey string `json:"sshPrivateKey"`
	SSHPassphrase string `json:"sshPassphrase"`
	Group         string `json:"group"`
	Remark        string `json:"remark"`
}

func normalizeSSHEnrollRequest(req sshEnrollRequest) (sshEnrollRequest, fleet.AgentEndpoint, error) {
	req.Name = strings.TrimSpace(req.Name)
	req.Endpoint = strings.TrimSpace(req.Endpoint)
	req.SSHHost = strings.TrimSpace(req.SSHHost)
	req.SSHUser = strings.TrimSpace(req.SSHUser)
	req.AuthMode = strings.TrimSpace(req.AuthMode)
	req.Group = strings.TrimSpace(req.Group)
	req.Remark = strings.TrimSpace(req.Remark)

	if req.Name == "" || len(req.Name) > 64 {
		return req, fleet.AgentEndpoint{}, errors.New("invalid node name")
	}
	endpoint, err := fleet.ParseAgentEndpoint(req.Endpoint)
	if err != nil {
		return req, fleet.AgentEndpoint{}, errors.New("invalid private endpoint")
	}
	if req.SSHHost == "" {
		req.SSHHost = endpoint.Address().String()
	}
	if len(req.SSHHost) > 253 {
		return req, fleet.AgentEndpoint{}, errors.New("invalid ssh host")
	}
	for _, r := range req.SSHHost {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == ':') {
			return req, fleet.AgentEndpoint{}, errors.New("invalid ssh host")
		}
	}
	if req.SSHPort == 0 {
		req.SSHPort = 22
	}
	if req.SSHPort < 1 || req.SSHPort > 65535 {
		return req, fleet.AgentEndpoint{}, errors.New("invalid ssh port")
	}
	if req.SSHUser == "" {
		req.SSHUser = "root"
	}
	if req.SSHUser != "root" {
		return req, fleet.AgentEndpoint{}, errors.New("ssh user must be root")
	}
	if req.AuthMode == "" {
		if req.SSHPrivateKey != "" {
			req.AuthMode = "key"
		} else {
			req.AuthMode = "password"
		}
	}
	switch req.AuthMode {
	case "password":
		if req.SSHPassword == "" {
			return req, fleet.AgentEndpoint{}, errors.New("ssh password required")
		}
	case "key":
		if strings.TrimSpace(req.SSHPrivateKey) == "" {
			return req, fleet.AgentEndpoint{}, errors.New("ssh private key required")
		}
	default:
		return req, fleet.AgentEndpoint{}, errors.New("unsupported ssh auth mode")
	}
	return req, endpoint, nil
}

func buildSSHAuth(req sshEnrollRequest) ([]ssh.AuthMethod, error) {
	if req.AuthMode == "password" {
		return []ssh.AuthMethod{
			ssh.Password(req.SSHPassword),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = req.SSHPassword
				}
				return answers, nil
			}),
		}, nil
	}
	var signer ssh.Signer
	var err error
	if req.SSHPassphrase != "" {
		signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(req.SSHPrivateKey), []byte(req.SSHPassphrase))
	} else {
		signer, err = ssh.ParsePrivateKey([]byte(req.SSHPrivateKey))
	}
	if err != nil {
		return nil, errors.New("invalid ssh private key")
	}
	return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
}

func dialTargetSSH(ctx context.Context, req sshEnrollRequest) (*ssh.Client, error) {
	auth, err := buildSSHAuth(req)
	if err != nil {
		return nil, err
	}
	cfg := &ssh.ClientConfig{
		User:            req.SSHUser,
		Auth:            auth,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         15 * time.Second,
	}
	addr := net.JoinHostPort(req.SSHHost, strconv.Itoa(req.SSHPort))
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	c, chans, reqs, err := ssh.NewClientConn(rawConn, addr, cfg)
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	return ssh.NewClient(c, chans, reqs), nil
}

func runSSHCommand(client *ssh.Client, command string, stdin io.Reader) (string, string, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", "", err
	}
	defer sess.Close()
	if stdin != nil {
		sess.Stdin = stdin
	}
	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	err = sess.Run(command)
	return strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()), err
}

func normalizeTargetArch(raw string) (string, bool) {
	switch strings.TrimSpace(raw) {
	case "x86_64", "amd64":
		return "amd64", true
	case "aarch64", "arm64":
		return "arm64", true
	default:
		return "", false
	}
}

func localELFArch(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	header := make([]byte, 20)
	if _, err := io.ReadFull(f, header); err != nil {
		return "", false
	}
	if !bytes.Equal(header[:6], []byte{0x7f, 'E', 'L', 'F', 2, 1}) {
		return "", false
	}
	switch binary.LittleEndian.Uint16(header[18:20]) {
	case 62:
		return "amd64", true
	case 183:
		return "arm64", true
	default:
		return "", false
	}
}

func findLocalFleetAgentBinary(arch string) (string, bool) {
	candidates := []string{
		"/etc/1panel/fleet-binaries/fleet-agent-linux-" + arch,
		"/usr/local/sbin/fleet-agent",
	}
	for _, p := range candidates {
		if a, ok := localELFArch(p); ok && a == arch {
			return p, true
		}
	}
	return "", false
}

func findLocalNativeAgentBinary(arch string) (string, bool) {
	candidates := []string{
		"/etc/1panel/fleet-binaries/1panel-agent-linux-" + arch,
		"/usr/local/bin/1panel-agent",
	}
	for _, p := range candidates {
		if a, ok := localELFArch(p); ok && a == arch {
			return p, true
		}
	}
	return "", false
}

func uploadFileOverSSH(client *ssh.Client, localPath, remotePath string, mode string) error {
	data, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	tmp := remotePath + ".tmp.$$"
	cmd := fmt.Sprintf("umask 022 && cat > %s && chmod %s %s && mv -f %s %s", tmp, mode, tmp, tmp, remotePath)
	_, stderr, err := runSSHCommand(client, cmd, bytes.NewReader(data))
	if err != nil {
		if stderr != "" {
			return errors.New(stderr)
		}
		return err
	}
	return nil
}

// quickEnrollSSH performs the complete mTLS node enrollment over an ephemeral
// administrator-supplied SSH connection without storing any SSH credentials:
// 1) verify target systemd + local 1panel agent.sock + fleet-agent binary;
// 2) generate private key & CSR locally on target (private key never leaves);
// 3) issue/consume/approve/sign mTLS certificate on Core;
// 4) pipe CA-pinned pairing JSON into target fleet-agent install and start systemd unit;
// 5) run an immediate mTLS health probe.
func (a API) quickEnrollSSH(c *gin.Context) {
	var rawReq sshEnrollRequest
	if !read(c, &rawReq) {
		return
	}
	req, endpoint, err := normalizeSSHEnrollRequest(rawReq)
	if err != nil {
		fail(c, 400, "FLEET_INVALID_INPUT")
		return
	}
	if a.LoadCA == nil || a.PrepareClient == nil || a.LoadClient == nil {
		fail(c, 503, "FLEET_CA_UNAVAILABLE")
		return
	}
	cp, ca, err := a.LoadCA()
	if err != nil || ca == nil {
		fail(c, 503, "FLEET_CA_UNAVAILABLE")
		return
	}
	caFP, err := fleet.CertificateFingerprint(ca.CertificatePEM())
	if err != nil {
		fail(c, 503, "FLEET_CA_UNAVAILABLE")
		return
	}

	ctx := c.Request.Context()
	who := actor(c)

	sshClient, err := dialTargetSSH(ctx, req)
	if err != nil {
		c.AbortWithStatusJSON(502, gin.H{"code": 502, "message": "SSH_CONNECT_FAILED", "detail": err.Error()})
		return
	}
	defer sshClient.Close()

	// Step 1: check Linux + systemd + /etc/1panel/agent.sock + CPU architecture.
	archOut, stderr, err := runSSHCommand(sshClient, "test \"$(uname -s)\" = Linux && test -d /run/systemd/system && uname -m", nil)
	if err != nil {
		c.AbortWithStatusJSON(422, gin.H{"code": 422, "message": "SSH_TARGET_UNSUPPORTED", "detail": stderr})
		return
	}
	targetArch, okArch := normalizeTargetArch(archOut)
	if !okArch {
		c.AbortWithStatusJSON(422, gin.H{"code": 422, "message": "SSH_ARCH_UNSUPPORTED", "detail": archOut})
		return
	}
	if _, _, err := runSSHCommand(sshClient, "test -S /etc/1panel/agent.sock", nil); err != nil {
		// Auto-provision (or refresh broken) 1panel-agent on target when /etc/1panel/agent.sock is missing.
		if localNative, found := findLocalNativeAgentBinary(targetArch); found {
			_, _, _ = runSSHCommand(sshClient, "systemctl stop 1panel-agent.service 2>/dev/null || true", nil)
			if err := uploadFileOverSSH(sshClient, localNative, "/usr/local/bin/1panel-agent", "0755"); err != nil {
				c.AbortWithStatusJSON(502, gin.H{"code": 502, "message": "SSH_UPLOAD_FAILED", "detail": "upload 1panel-agent failed: " + err.Error()})
				return
			}
		} else if _, _, binErr := runSSHCommand(sshClient, "test -x /usr/local/bin/1panel-agent", nil); binErr != nil {
			c.AbortWithStatusJSON(422, gin.H{
				"code":    422,
				"message": "SSH_NATIVE_AGENT_SOCKET_MISSING",
				"detail":  "target missing /etc/1panel/agent.sock and Core has no matching linux/" + targetArch + " 1panel-agent binary",
			})
			return
		}
		initCtlCmd := `if [ ! -f /usr/local/bin/1pctl ]; then umask 022 && mkdir -p /opt/1panel/db /opt/1panel/log /opt/1panel/conf /opt/1panel/tmp /opt/1panel/backup /opt/1panel/apps /opt/1panel/www /etc/1panel && cat > /usr/local/bin/1pctl && chmod 0755 /usr/local/bin/1pctl; else cat >/dev/null; fi`
		if _, stderr, err := runSSHCommand(sshClient, initCtlCmd, strings.NewReader(minimalTarget1pctl)); err != nil {
			c.AbortWithStatusJSON(502, gin.H{"code": 502, "message": "SSH_NATIVE_AGENT_START_FAILED", "detail": stderr})
			return
		}
		startNativeCmd := `if [ ! -f /etc/systemd/system/1panel-agent.service ]; then umask 022 && cat > /etc/systemd/system/1panel-agent.service && chmod 0644 /etc/systemd/system/1panel-agent.service; else cat >/dev/null; fi && systemctl daemon-reload && systemctl enable --now 1panel-agent.service && i=0; while [ ! -S /etc/1panel/agent.sock ] && [ "$i" -lt 20 ]; do sleep 1; i=$((i+1)); done; test -S /etc/1panel/agent.sock`
		if _, stderr, err := runSSHCommand(sshClient, startNativeCmd, strings.NewReader(panelAgentServiceUnit)); err != nil {
			c.AbortWithStatusJSON(502, gin.H{"code": 502, "message": "SSH_NATIVE_AGENT_START_FAILED", "detail": stderr})
			return
		}
	}

	// Step 2: ensure /usr/local/sbin/fleet-agent exists on target.
	if _, _, err := runSSHCommand(sshClient, "test -x /usr/local/sbin/fleet-agent", nil); err != nil {
		localBin, found := findLocalFleetAgentBinary(targetArch)
		if !found {
			c.AbortWithStatusJSON(422, gin.H{
				"code":    422,
				"message": "SSH_AGENT_BINARY_MISSING",
				"detail":  "target missing /usr/local/sbin/fleet-agent and Core has no matching linux/" + targetArch + " binary",
			})
			return
		}
		if err := uploadFileOverSSH(sshClient, localBin, "/usr/local/sbin/fleet-agent", "0755"); err != nil {
			c.AbortWithStatusJSON(502, gin.H{"code": 502, "message": "SSH_UPLOAD_FAILED", "detail": err.Error()})
			return
		}
	}

	// Step 3: generate or read CSR locally on target (private key remains on target).
	csrCmd := `umask 077 && install -d -o root -g root -m 0700 /etc/1panel/fleet-agent && if [ -f /etc/1panel/fleet-agent/agent-identity.json ]; then /usr/local/sbin/fleet-agent -dir /etc/1panel/fleet-agent csr; else /usr/local/sbin/fleet-agent -dir /etc/1panel/fleet-agent init; fi`
	csrStdout, csrStderr, err := runSSHCommand(sshClient, csrCmd, nil)
	if err != nil {
		c.AbortWithStatusJSON(502, gin.H{"code": 502, "message": "SSH_BOOTSTRAP_FAILED", "detail": csrStderr})
		return
	}
	var csrResp struct {
		CSR         string `json:"csr"`
		Fingerprint string `json:"fingerprint"`
	}
	if json.Unmarshal([]byte(csrStdout), &csrResp) != nil || csrResp.CSR == "" {
		c.AbortWithStatusJSON(502, gin.H{"code": 502, "message": "SSH_INVALID_CSR_OUTPUT"})
		return
	}

	// Step 4: issue invitation, consume CSR, verify fingerprint, approve & sign mTLS cert.
	inv, err := a.Store.Issue(ctx, who, req.Name, endpoint.URL(), 5*time.Minute)
	if err != nil {
		result(c, nil, err)
		return
	}
	node, err := a.Store.Consume(ctx, who, inv.Token, []byte(csrResp.CSR))
	if err != nil {
		result(c, nil, err)
		return
	}
	if csrResp.Fingerprint != "" && node.CSRFingerprint != csrResp.Fingerprint {
		fail(c, 409, "FLEET_CSR_FINGERPRINT_MISMATCH")
		return
	}
	if err := a.Store.Approve(ctx, who, node.ID, node.CSRFingerprint); err != nil {
		result(c, nil, err)
		return
	}
	if req.Group != "" || req.Remark != "" {
		_ = a.Store.UpdateMetadata(ctx, who, node.ID, registry.Metadata{
			DisplayName: req.Name,
			Group:       req.Group,
			Remark:      req.Remark,
		})
	}
	certPEM, err := a.Store.IssueCertificate(ctx, who, node.ID, cp, ca, 90*24*time.Hour)
	if err != nil {
		result(c, nil, err)
		return
	}
	clientPEM, err := a.PrepareClient(cp, node.ID, ca)
	if err != nil {
		fail(c, 503, "FLEET_CLIENT_UNAVAILABLE")
		return
	}
	pairing := fleet.Pairing{
		ControlPlaneID:   cp,
		NodeID:           node.ID,
		Endpoint:         endpoint.URL(),
		CA:               string(ca.CertificatePEM()),
		AgentCertificate: string(certPEM),
		CoreCertificate:  string(clientPEM),
		CAFingerprint:    caFP,
	}
	if _, err := pairing.Validate(caFP, time.Now()); err != nil {
		fail(c, 409, "FLEET_CERTIFICATE_INVALID")
		return
	}
	pairingBytes, err := json.Marshal(pairing)
	if err != nil {
		fail(c, 500, "FLEET_INTERNAL_ERROR")
		return
	}

	// Step 5: install pairing JSON via stdin and activate hardened systemd service.
	installCmd := fmt.Sprintf("umask 077 && rm -f /etc/1panel/fleet-agent/agent-pairing.json && /usr/local/sbin/fleet-agent -dir /etc/1panel/fleet-agent -ca-fingerprint %s install", caFP)
	if _, stderr, err := runSSHCommand(sshClient, installCmd, bytes.NewReader(pairingBytes)); err != nil {
		c.AbortWithStatusJSON(502, gin.H{"code": 502, "message": "SSH_PAIRING_INSTALL_FAILED", "detail": stderr})
		return
	}
	serviceCmd := "umask 022 && cat > /etc/systemd/system/fleet-agent.service && chmod 0644 /etc/systemd/system/fleet-agent.service && systemctl daemon-reload && systemctl enable fleet-agent.service && systemctl restart fleet-agent.service && sleep 1 && systemctl is-active fleet-agent.service"
	if _, stderr, err := runSSHCommand(sshClient, serviceCmd, strings.NewReader(fleetAgentServiceUnit)); err != nil {
		c.AbortWithStatusJSON(502, gin.H{"code": 502, "message": "SSH_SERVICE_START_FAILED", "detail": stderr})
		return
	}

	// Step 6: immediate connectivity probe (with 1 brief retry while port binds).
	refreshed, err := a.Store.Get(ctx, node.ID)
	if err == nil {
		node = refreshed
	}
	m := monitor.Monitor{Store: a.Store, LoadCA: a.LoadCA, LoadClient: a.LoadClient, OnHealthEvent: a.OnHealthEvent}
	probed := false
	var latencyMs int64
	for attempt := 0; attempt < 2; attempt++ {
		if healthStatus, probeErr := m.Probe(ctx, node); probeErr == nil {
			probed = true
			latencyMs = healthStatus.LatencyMs
			break
		}
		time.Sleep(1500 * time.Millisecond)
	}
	if updated, err := a.Store.Get(ctx, node.ID); err == nil {
		node = updated
	}
	ok(c, gin.H{
		"node":      node,
		"probed":    probed,
		"latencyMs": latencyMs,
	})
}
