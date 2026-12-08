package adminapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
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
	ResumeID string `json:"resumeId"`
	CompensateOnly bool `json:"compensateOnly"`
	Name          string `json:"name"`
	Endpoint      string `json:"endpoint"`
	SSHHost       string `json:"sshHost"`
	SSHPort       int    `json:"sshPort"`
	SSHUser       string `json:"sshUser"`
	SSHHostFingerprint string `json:"sshHostFingerprint"`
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
	req.SSHHost = strings.ToLower(strings.TrimSpace(req.SSHHost))
	req.SSHHostFingerprint = strings.TrimSpace(req.SSHHostFingerprint)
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
	if !sshUserPattern.MatchString(req.SSHUser) {
		return req, fleet.AgentEndpoint{}, errors.New("invalid ssh user")
	}
	if !validSSHHostFingerprint(req.SSHHostFingerprint) {
		return req, fleet.AgentEndpoint{}, errors.New("verified SSH host fingerprint required")
	}
	if ip := net.ParseIP(req.SSHHost); ip != nil { req.SSHHost = ip.String() } else { req.SSHHost = strings.TrimSuffix(req.SSHHost, ".") }
	if req.SSHHost == "" { return req, fleet.AgentEndpoint{}, errors.New("invalid ssh host") }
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

var sshUserPattern = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_.-]{0,63}$")
var sshEnrollmentLock sync.Mutex
var errSSHHostKeyMismatch = errors.New("SSH host key mismatch")

func validSSHHostFingerprint(fp string) bool {
	if !strings.HasPrefix(fp, "SHA256:") { return false }
	encoded := strings.TrimPrefix(fp, "SHA256:")
	decoded, err := base64.RawStdEncoding.Strict().DecodeString(encoded)
	return err == nil && len(decoded) == 32 && base64.RawStdEncoding.EncodeToString(decoded) == encoded
}

func pinnedSSHHostKey(expected string, persist func(string) error) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		actual := ssh.FingerprintSHA256(key)
		if !validSSHHostFingerprint(expected) || actual != expected { return errSSHHostKeyMismatch }
		return persist(actual)
	}
}

type sshTarget struct {
	*ssh.Client
	sudo bool
	stop func() bool
}

func (t *sshTarget) Close() error {
	if t.stop != nil { t.stop() }
	return t.Client.Close()
}

func dialTargetSSH(ctx context.Context, req sshEnrollRequest, persist func(string) error) (*sshTarget, error) {
	auth, err := buildSSHAuth(req)
	if err != nil { return nil, err }
	cfg := &ssh.ClientConfig{
		User: req.SSHUser,
		Auth: auth,
		HostKeyCallback: pinnedSSHHostKey(req.SSHHostFingerprint, persist),
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519,ssh.KeyAlgoECDSA256,ssh.KeyAlgoECDSA384,ssh.KeyAlgoECDSA521,ssh.KeyAlgoRSASHA512,ssh.KeyAlgoRSASHA256},
		Timeout: 15*time.Second,
	}
	addr := net.JoinHostPort(req.SSHHost, strconv.Itoa(req.SSHPort))
	dialer := &net.Dialer{Timeout: 15*time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil { return nil, err }
	stop := context.AfterFunc(ctx, func(){ _ = rawConn.Close() })
	_ = rawConn.SetDeadline(time.Now().Add(15*time.Second))
	c, chans, reqs, err := ssh.NewClientConn(rawConn, addr, cfg)
	if err != nil { stop(); _ = rawConn.Close(); return nil, err }
	_ = rawConn.SetDeadline(time.Time{})
	return &sshTarget{Client:ssh.NewClient(c,chans,reqs), sudo:req.SSHUser!="root", stop:stop}, nil
}

func quoteSSHCommand(command string) string {
	return "'" + strings.ReplaceAll(command, "'", "'\\''") + "'"
}

func runSSHCommand(client *sshTarget, command string, stdin io.Reader) (string, string, error) {
	sess, err := client.NewSession()
	if err != nil { return "", "", err }
	defer sess.Close()
	if stdin != nil { sess.Stdin = stdin }
	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	if client.sudo { command = "sudo -n -- /bin/sh -c " + quoteSSHCommand(command) }
	err = sess.Run(command)
	return strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()), err
}

// Reject a busy listener, an address not assigned to the target and insufficient
// space before uploading binaries. All shell fragments are fixed or generated
// from an already validated literal IP/port, never arbitrary user strings.
func checkSSHResources(client *sshTarget, endpoint fleet.AgentEndpoint) error {
	cmd:="set -e; command -v ip >/dev/null; command -v ss >/dev/null; command -v df >/dev/null; command -v awk >/dev/null; addresses=$(ip -o addr show); printf '%s\\n' \"$addresses\" | awk '{split($4,a,\"/\");print a[1]}'"
	out,_,err:=runSSHCommand(client,cmd,nil)
	if err!=nil{return err}
	want:=net.ParseIP(endpoint.Address().String())
	found:=false
	for _,line:=range strings.Fields(out){if ip:=net.ParseIP(line);ip!=nil && ip.Equal(want){found=true;break}}
	if !found{return errors.New("endpoint address not assigned")}
	cmd=fmt.Sprintf("set -e; listeners=$(ss -H -ltn 'sport = :%d'); test -z \"$listeners\"; for p in /usr/local /etc /opt; do test -d \"$p\"; space=$(df -Pk \"$p\" | awk 'END {print $4}'); test \"$space\" -ge 524288; done",endpoint.Port())
	_,_,err=runSSHCommand(client,cmd,nil)
	return err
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

func uploadFileOverSSH(client *sshTarget, localPath, remotePath string, mode string) error {
	f, err := os.Open(localPath)
	if err != nil { return err }
	defer f.Close()
	cmd := fmt.Sprintf("set -eu; umask 077; tmp=$(mktemp %s.fleet.XXXXXXXX); trap 'rm -f \"$tmp\"' EXIT; cat > \"$tmp\"; chmod %s \"$tmp\"; ln -T \"$tmp\" %s",remotePath,mode,remotePath)
	_, _, err = runSSHCommand(client,cmd,f)
	return err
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
	if !req.CompensateOnly && (a.LoadCA == nil || a.PrepareClient == nil || a.LoadClient == nil) {
		fail(c, 503, "FLEET_CA_UNAVAILABLE")
		return
	}
	var cp string
	var ca *fleet.CertificateAuthority
	if !req.CompensateOnly {
		cp,ca,err=a.LoadCA()
		if err!=nil||ca==nil{fail(c,503,"FLEET_CA_UNAVAILABLE");return}
	} else if req.ResumeID==""{fail(c,400,"FLEET_INVALID_INPUT");return}

	ctx := c.Request.Context()
	who := actor(c)
	if !sshEnrollmentLock.TryLock() { fail(c, 409, "SSH_ENROLLMENT_BUSY"); return }; defer sshEnrollmentLock.Unlock()

	var journal registry.SSHEnrollmentTransaction
	if req.ResumeID!="" {
		journal,err=a.Store.SSHEnrollment(ctx,req.ResumeID)
		if err!=nil {result(c,nil,err);return}
		if journal.State!="open" || (req.CompensateOnly && (journal.NodeID!=""||journal.FleetBinarySHA256=="")) || (!req.CompensateOnly && journal.NodeID=="") || journal.Name!=req.Name || journal.Endpoint!=endpoint.URL() || journal.SSHHost!=req.SSHHost || journal.SSHPort!=req.SSHPort || journal.Fingerprint!=req.SSHHostFingerprint {
			fail(c,409,"SSH_RESUME_CONFLICT");return
		}
	} else if err := a.Store.CheckSSHEnrollmentTarget(ctx,req.Name,endpoint.URL()); err != nil { result(c,nil,err); return }
	addr := net.JoinHostPort(req.SSHHost, strconv.Itoa(req.SSHPort))
	if err := a.Store.CheckSSHPin(ctx, addr, req.SSHHostFingerprint); err != nil { fail(c, 409, "SSH_HOST_KEY_CHANGED"); return }
	sshClient, err := dialTargetSSH(ctx, req, func(fp string) error { return a.Store.PinSSHHost(ctx, addr, fp, who) })
	if err != nil {
		if errors.Is(err, errSSHHostKeyMismatch) { fail(c, 409, "SSH_HOST_KEY_CHANGED"); return }
		fail(c, 502, "SSH_CONNECT_FAILED")
		return
	}
	defer sshClient.Close()
	if _, _, err := runSSHCommand(sshClient, `test "$(id -u)" = 0`, nil); err != nil { fail(c, 403, "SSH_SUDO_REQUIRED"); return }
	if req.CompensateOnly {
		if err=a.compensateEnrollmentFleetBinary(ctx,sshClient,who,journal.ID);err!=nil{fail(c,409,"SSH_COMPENSATION_UNCONFIRMED");return}
		ok(c,gin.H{"transactionId":journal.ID,"state":"compensated_binary"})
		return
	}
	if req.ResumeID!="" {
		a.resumeSSHEnrollment(c,sshClient,journal,cp,ca,endpoint)
		return
	}
	if _, _, err := runSSHCommand(sshClient, `test ! -e /etc/1panel/fleet-agent/agent-pairing.json && test ! -L /etc/1panel/fleet-agent/agent-pairing.json && test ! -e /etc/systemd/system/fleet-agent.service && test ! -L /etc/systemd/system/fleet-agent.service && ! systemctl is-active --quiet fleet-agent.service`, nil); err != nil { fail(c,409,"SSH_EXISTING_FLEET_INSTALLATION"); return }
	if _, _, err := runSSHCommand(sshClient, `command -v systemctl >/dev/null && command -v mktemp >/dev/null && command -v install >/dev/null && command -v ln >/dev/null && test -r /etc/os-release`, nil); err != nil { fail(c,422,"SSH_PREFLIGHT_FAILED"); return }

	// Step 1: check Linux + systemd + /etc/1panel/agent.sock + CPU architecture.
	archOut, _, err := runSSHCommand(sshClient, "test \"$(uname -s)\" = Linux && test -d /run/systemd/system && uname -m", nil)
	if err != nil {
		fail(c, 422, "SSH_TARGET_UNSUPPORTED")
		return
	}
	targetArch, okArch := normalizeTargetArch(archOut)
	if !okArch {
		fail(c, 422, "SSH_ARCH_UNSUPPORTED")
		return
	}
	if err := checkSSHResources(sshClient,endpoint); err != nil { fail(c,422,"SSH_RESOURCES_PREFLIGHT_FAILED"); return }
	// Keep the existing Fleet-only enrollment path for running native Agents.
	// A fresh managed target gets its binaries from Core's matching signed package.
	_, _, socketErr := runSSHCommand(sshClient, "test -S /etc/1panel/agent.sock", nil)
	_, _, binaryErr := runSSHCommand(sshClient, "test -x /usr/local/sbin/fleet-agent", nil)
	var stage string
	var release fleet.ReleaseManifest
	if socketErr != nil && fleet.Env("MANAGED_ENROLLMENT") == "true" {
		const blankTarget = `set -eu; for p in /usr/local/bin/1panel-core /usr/local/bin/1panel-agent /usr/local/bin/1pctl /usr/local/sbin/fleet-agent /usr/local/sbin/fleet-updater /etc/1panel /opt/1panel /var/lib/1panel-fleet-install /usr/local/lib/1panel-fleet /etc/systemd/system/1panel-agent.service.d /etc/systemd/system/1panel-core.service.d; do test ! -e "$p" && test ! -L "$p" || exit 1; done; for unit in 1panel-core.service 1panel-agent.service fleet-agent.service fleet-updater.timer; do state=$(systemctl show -p LoadState --value "$unit") || test "$state" = not-found; test "$state" = not-found; done`
		if _, _, err := runSSHCommand(sshClient, blankTarget, nil); err != nil {
			fail(c, 409, "SSH_EXISTING_NATIVE_INSTALLATION")
			return
		}
		if _, _, err := runSSHCommand(sshClient, "test -x /usr/bin/python3 && command -v tar >/dev/null && command -v sha256sum >/dev/null", nil); err != nil {
			fail(c, 422, "SSH_UPDATER_PREFLIGHT_FAILED")
			return
		}
		release, stage, err = stageSSHRelease(ctx, "", targetArch)
		if err != nil {
			fail(c, 409, "SSH_VERIFIED_RELEASE_MISSING")
			return
		}
		defer os.RemoveAll(stage)
	}
	if binaryErr != nil {
		if _, found := findLocalFleetAgentBinary(targetArch); stage == "" && !found {
			fail(c, 422, "SSH_AGENT_BINARY_MISSING")
			return
		}
	} else if _, _, err := runSSHCommand(sshClient, `test ! -L /usr/local/sbin/fleet-agent && test -f /usr/local/sbin/fleet-agent && test "$(stat -c %u /usr/local/sbin/fleet-agent)" = 0 && test -z "$(find /usr/local/sbin/fleet-agent -maxdepth 0 -perm /022 -print)"`, nil); err != nil {
		fail(c, 409, "SSH_EXISTING_BINARY_UNSAFE")
		return
	}
	journal, err = a.Store.BeginSSHEnrollment(ctx, who, req.Name, endpoint.URL(), req.SSHHost, req.SSHPort, req.SSHHostFingerprint)
	if err != nil { result(c, nil, err); return }
	defer a.tryEnrollmentCompensation(ctx, sshClient, who, journal.ID)
	if stage != "" {
		if err := a.Store.RecordSSHRelease(ctx, who, journal.ID, release.SHA256); err != nil {
			result(c, nil, err)
			return
		}
		journal.ReleaseDigest = release.SHA256
	}
	if socketErr != nil {
		// An older standalone Core can still enroll a target without its Updater.
		if stage == "" {
			if _, _, err := runSSHCommand(sshClient, `test ! -e /usr/local/bin/1panel-agent && test ! -L /usr/local/bin/1panel-agent && test ! -e /usr/local/bin/1pctl && test ! -L /usr/local/bin/1pctl && test ! -e /etc/systemd/system/1panel-agent.service && ! systemctl is-active --quiet 1panel-agent.service && test ! -e /opt/1panel/db`, nil); err != nil {
				fail(c, 409, "SSH_EXISTING_NATIVE_INSTALLATION")
				return
			}
		}
		localNative, found := findLocalNativeAgentBinary(targetArch)
		if stage != "" {
			localNative, found = filepath.Join(stage, "1panel-agent-linux-"+targetArch), true
		}
		if found {
			if err := uploadFileOverSSH(sshClient, localNative, "/usr/local/bin/1panel-agent", "0755"); err != nil {
				fail(c, 502, "SSH_UPLOAD_FAILED")
				return
			}
		} else {
			c.AbortWithStatusJSON(422, gin.H{
				"code":    422,
				"message": "SSH_NATIVE_AGENT_SOCKET_MISSING",
				"detail":  "target missing /etc/1panel/agent.sock and Core has no matching linux/" + targetArch + " 1panel-agent binary",
			})
			return
		}
		initCtlCmd := `set -C; if [ ! -f /usr/local/bin/1pctl ]; then umask 022 && mkdir -p /opt/1panel/db /opt/1panel/log /opt/1panel/conf /opt/1panel/tmp /opt/1panel/backup /opt/1panel/apps /opt/1panel/www /etc/1panel && cat > /usr/local/bin/1pctl && chmod 0755 /usr/local/bin/1pctl; else cat >/dev/null; fi`
		if _, _, err := runSSHCommand(sshClient, initCtlCmd, strings.NewReader(minimalTarget1pctl)); err != nil {
			fail(c, 502, "SSH_NATIVE_AGENT_START_FAILED")
			return
		}
		startNativeCmd := `set -eC; if [ ! -f /etc/systemd/system/1panel-agent.service ]; then umask 022 && cat > /etc/systemd/system/1panel-agent.service && chmod 0644 /etc/systemd/system/1panel-agent.service; else cat >/dev/null; fi && systemctl daemon-reload && systemctl enable --now 1panel-agent.service && i=0; while [ ! -S /etc/1panel/agent.sock ] && [ "$i" -lt 20 ]; do sleep 1; i=$((i+1)); done; test -S /etc/1panel/agent.sock`
		if _, _, err := runSSHCommand(sshClient, startNativeCmd, strings.NewReader(panelAgentServiceUnit)); err != nil {
			fail(c, 502, "SSH_NATIVE_AGENT_START_FAILED")
			return
		}
	}

	// Step 2: ensure /usr/local/sbin/fleet-agent exists on target.
	if binaryErr != nil {
		localBin, found := findLocalFleetAgentBinary(targetArch)
		if stage != "" {
			localBin, found = filepath.Join(stage, "fleet-agent-linux-"+targetArch), true
		}
		if !found {
			c.AbortWithStatusJSON(422, gin.H{
				"code":    422,
				"message": "SSH_AGENT_BINARY_MISSING",
				"detail":  "target missing /usr/local/sbin/fleet-agent and Core has no matching linux/" + targetArch + " binary",
			})
			return
		}
		if err := a.publishEnrollmentFleetBinary(ctx,sshClient,who,journal,localBin); err != nil {
			fail(c, 502, "SSH_UPLOAD_FAILED")
			return
		}
	}

	if err:=a.Store.AdvanceSSHEnrollment(ctx,who,journal.ID,"prepared","native_ready");err!=nil{result(c,nil,err);return}
	// Step 3: generate or read CSR locally on target (private key remains on target).
	csrCmd := `umask 077 && install -d -o root -g root -m 0700 /etc/1panel/fleet-agent && if [ -f /etc/1panel/fleet-agent/agent-identity.json ]; then /usr/local/sbin/fleet-agent -dir /etc/1panel/fleet-agent csr; else /usr/local/sbin/fleet-agent -dir /etc/1panel/fleet-agent init; fi`
	csrStdout, _, err := runSSHCommand(sshClient, csrCmd, nil)
	if err != nil {
		fail(c, 502, "SSH_BOOTSTRAP_FAILED")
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

	// Validate CSR independently before writing any registry record.
	_,fp,err:=fleet.ValidateEnrollmentCSR([]byte(csrResp.CSR))
	if err!=nil || fp!=csrResp.Fingerprint {fail(c,409,"FLEET_CSR_FINGERPRINT_MISMATCH");return}
	if err:=a.Store.AdvanceSSHEnrollment(ctx,who,journal.ID,"native_ready","csr_ready");err!=nil{result(c,nil,err);return}
	// Step 4: issue invitation, consume CSR, verify fingerprint, approve & sign mTLS cert.
	inv, err := a.Store.Issue(ctx, who, req.Name, endpoint.URL(), 5*time.Minute)
	if err != nil {
		result(c, nil, err)
		return
	}
	node, err := a.Store.ConsumeSSHEnrollment(ctx, who, journal.ID, inv.Token, []byte(csrResp.CSR))
	if err != nil {
		cleanup,cancel:=context.WithTimeout(context.WithoutCancel(ctx),5*time.Second)
		_ = a.Store.RevokeInvitation(cleanup,who,inv.Invitation.ID)
		cancel()
		result(c, nil, err)
		return
	}
	journal.NodeID=node.ID
	journal.Phase="registered"
	if saved,e:=a.Store.SSHEnrollment(ctx,journal.ID);e==nil{discardEnrollmentReceipt(ctx,sshClient,saved)}
	a.completeSSHEnrollment(c, sshClient, journal, node, cp, ca, endpoint, req.Group, req.Remark, stage, targetArch, release.Version)
}
