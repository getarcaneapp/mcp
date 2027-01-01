// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build e2e

package suite

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The SFTP server of the backup scenarios (Arcane v3.6.0 stores backups over
// SFTP): sshd with its built-in SFTP subsystem, in a container of the
// estate's daemon, from the image of the suite's Git servers, which holds
// sshd. It takes a password or the key of sftpUserKey, and everything it
// stores is under /srv/sftp, which goes with the container.
const (
	sftpUser     = "mcpe2e"
	sftpPassword = "mcpe2e-sftp-password"
	sftpRoot     = "/srv/sftp"
)

// sftpServerScript serves sshd on :22 as process 1, whose SIGHUP reads the
// host key again. PerSourcePenalties, where sshd knows it, is off: every
// call reaches the server from the same address, and the refused passwords
// of one scenario would shut out the next.
const sftpServerScript = `set -e
command -v sshd >/dev/null || apk add -q --no-cache openssh-server
adduser -D -h ` + sftpRoot + ` ` + sftpUser + `
echo "` + sftpUser + `:$SFTP_PASSWORD" | chpasswd 2>/dev/null
mkdir -p /run/sshd /var/empty /srv/keys
printf '%s\n' "$USER_KEY" > /srv/keys/` + sftpUser + `
printf '%s\n' "$HOST_KEY" > /srv/host_key && chmod 600 /srv/host_key
set -- -f /dev/null -h /srv/host_key -p 22 -o PasswordAuthentication=yes -o AuthorizedKeysFile=/srv/keys/%u -o "Subsystem=sftp internal-sftp" -o ForceCommand=internal-sftp
sshd=$(command -v sshd)
"$sshd" -t "$@" -o PerSourcePenalties=no 2>/dev/null && set -- "$@" -o PerSourcePenalties=no
exec "$sshd" -D -e "$@"
`

// sftpServer is a running SFTP server.
type sftpServer struct {
	t           *T
	ContainerID string
	// Endpoint is the host and port Arcane reaches it at, from outside the
	// daemon and from a container in it.
	Endpoint string
	// HostKey is its public host key, as Arcane shows it.
	HostKey string
	// UserKey is the private key its user can sign in with.
	UserKey string
}

// sftpStart starts an SFTP server on the daemon of st's environment and
// removes it when st's test ends.
func sftpStart(st *T, name string) *sftpServer {
	st.Helper()
	ip := platformDindIP(st)
	platformPull(st, projGitImage, projGitImageTag)
	hostKey, hostPublic := gitcredKey(st.T, "sftp host")
	userKey, userPublic := gitcredKey(st.T, "sftp user")
	// The image declares a volume, which has to go with the container.
	var volumes []string
	st.T.Cleanup(func() { sftpVolumesGone(st, volumes) })
	id := platformCreate(st, map[string]any{
		"name": name, "image": projGitImage + ":" + projGitImageTag,
		"entrypoint": []any{"sh", "-c", sftpServerScript},
		"env":        []any{"HOST_KEY=" + hostKey, "USER_KEY=" + userPublic, "SFTP_PASSWORD=" + sftpPassword},
		"ports":      map[string]any{"22": ""},
	}, map[string]any{"force": true, "volumes": true})
	for _, m := range platformList(st.platformMust("container.get", map[string]any{"containerId": id}), "mounts") {
		if Str(m, "type") == "volume" {
			volumes = append(volumes, Str(m, "name"))
		}
	}
	if len(volumes) == 0 {
		st.Fatalf("container.get of the SFTP server shows no volume")
	}
	s := &sftpServer{t: st, ContainerID: id, HostKey: sftpPublicKey(hostPublic), UserKey: userKey}
	s.Endpoint = net.JoinHostPort(ip, strconv.Itoa(platformPublicPort(st, id, 22)))
	s.awaitListening(1)
	return s
}

// sftpVolumesGone fails st's test when a volume of its server is still
// there. It runs as a cleanup, after the one that removes the container.
func sftpVolumesGone(st *T, volumes []string) {
	st.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, v := range volumes {
		res, err := st.caller.Call(ctx, "volume.get", map[string]any{"volumeName": v}, false)
		if err != nil || !res.IsError || statusOf(res.Text) != 404 {
			st.Errorf("volume %s of the SFTP server is still there, or cannot be read: %v %+v", v, err, res)
		}
	}
}

// sftpPublicKey is a line of authorized_keys without its comment.
func sftpPublicKey(line string) string {
	return strings.Join(strings.Fields(line)[:2], " ")
}

// awaitListening waits until sshd has listened times times.
func (s *sftpServer) awaitListening(times int) {
	s.t.Helper()
	s.t.Eventually(60*time.Second, "the SFTP server to listen", func() bool {
		logs := s.t.platformMust("container.logs", map[string]any{"containerId": s.ContainerID, "tail": "500", "seconds": 1})
		return strings.Count(Str(logs, "lines"), "Server listening on 0.0.0.0") >= times
	})
}

// exec runs script in the server as root and returns its output.
func (s *sftpServer) exec(script string) string {
	s.t.Helper()
	const done = "exec-done"
	res := s.t.platformAttempt("container.exec", map[string]any{"containerId": s.ContainerID, "command": "set -e; " + script + "; echo " + done})
	out := Str(res.Data, "output")
	if res.IsError || !strings.Contains(out, done) {
		s.t.Fatalf("%s in the SFTP server: %s", script, res.Text)
	}
	return strings.TrimSpace(strings.ReplaceAll(out, done, ""))
}

// files lists what the server stores under folder, a path below sftpRoot.
func (s *sftpServer) files(folder string) []string {
	s.t.Helper()
	return strings.Fields(s.exec("cd " + sftpRoot + "/" + folder + " && find . -type f"))
}

// replaceHostKey gives the server the host key of label, as a server set up
// anew has, and returns its public part.
func (s *sftpServer) replaceHostKey(label string) string {
	s.t.Helper()
	private, public := gitcredKey(s.t.T, label)
	logs := s.t.platformMust("container.logs", map[string]any{"containerId": s.ContainerID, "tail": "500", "seconds": 1})
	before := strings.Count(Str(logs, "lines"), "Server listening on 0.0.0.0")
	s.exec("printf '%s' '" + private + "' > /srv/host_key; kill -HUP 1")
	s.awaitListening(before + 1)
	return sftpPublicKey(public)
}

// changeHostKey gives the server another host key for the rest of t and
// returns its public part. The first one comes back when t ends, failed or
// not, so that the next surface finds the server as it was.
func (s *sftpServer) changeHostKey(t *T) string {
	t.Helper()
	t.T.Cleanup(func() {
		if back := s.replaceHostKey("sftp host"); back != s.HostKey {
			t.Errorf("the SFTP server's first host key = %s, want %s", back, s.HostKey)
		}
	})
	return s.replaceHostKey("sftp host 2")
}

// destination is a remote destination on the server, signed in with the
// password, that keeps its backups in the folder of prefix.
func (s *sftpServer) destination(name, prefix string) map[string]any {
	return map[string]any{
		"name": name, "type": "sftp", "endpoint": s.Endpoint, "accessKeyId": sftpUser, "secretAccessKey": sftpPassword, "prefix": prefix,
	}
}

// sftpShared starts the server a test's surfaces share, on manager a's
// daemon, which is manager b's too.
func sftpShared(t *testing.T) *sftpServer {
	t.Helper()
	st := platformSetup(t, BLocal)
	return sftpStart(st, st.Name("sftp"))
}
