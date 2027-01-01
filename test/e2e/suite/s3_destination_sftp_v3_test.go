// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build e2e

package suite

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// Remote destinations of the types Arcane v3.6.0 added, SFTP and Google
// Drive. SFTP destinations are saved, tested and changed on manager b, and on
// manager a one is used from its agent. No backup runs over SFTP there: Arcane
// serves the SFTP store to its helper container, and needs to find its own
// container in the Docker it manages for it, which the estate's managers,
// beside their daemon, cannot (platformPrivateSFTP makes one).

const (
	// sftpWrongHost is the refusal of a server whose host key is not the
	// saved one.
	sftpWrongHost = "the SFTP server's host key does not match the saved one; if the server's key was replaced, " +
		"clear the host key on the destination and save it again"
	// sftpWrongLogin starts the refusal of the username and password or key.
	sftpWrongLogin = "sign in to the SFTP server; check the username and the password or private key: "
)

// TestS3DestinationV3_SFTP drives SFTP destinations on manager b: the test of
// settings that are not saved, with the host key it shows, and what it
// refuses, create with a password and with a private key, reads, updates and
// the changes that need the password again, a server whose host key changed,
// what is locked while a policy uses the destination, and delete, which
// leaves the server's files.
func TestS3DestinationV3_SFTP(t *testing.T) {
	srv, s3 := sftpShared(t), platformStartS3(t)
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		folder := "one-" + t.Surface[:3]
		cfg := srv.destination(s3dName(t, "sftp"), sftpRoot+"/"+folder+"/")
		sftpTestConfiguration(t, srv, cfg)
		id := sftpCreate(t, srv, cfg, folder)
		sftpSaved(t, srv, id, cfg)
		sftpSortType(t, s3)
		sftpUpdate(t, srv, id, folder)
		sftpUsage(t, id)
		sftpHostKeyChange(t, srv, id)
		sftpDelete(t, srv, id, folder)
	})
}

// sftpTestConfiguration checks the test of settings that are not saved.
func sftpTestConfiguration(t *T, srv *sftpServer, cfg map[string]any) {
	t.Helper()
	const action = "s3_destination.test_configuration"
	res := t.Must(action, cfg)
	if Str(res, "message") != s3dConnectionOK || Str(res, "hostKey") != srv.HostKey {
		t.Fatalf("%s = %v, want the server's host key %s", action, res, srv.HostKey)
	}
	withKey := t.Must(action, s3dWith(cfg, "secretAccessKey", srv.UserKey, "hostKey", srv.HostKey))
	if Str(withKey, "message") != s3dConnectionOK || Str(withKey, "hostKey") != srv.HostKey {
		t.Fatalf("%s with a private key = %v", action, withKey)
	}
	_, other := gitcredKey(t.T, "another host")
	for _, c := range []struct {
		change map[string]any
		want   string
	}{
		{s3dWith(cfg, "secretAccessKey", "wrong"), sftpWrongLogin},
		{s3dWith(cfg, "accessKeyId", "nobody-here"), sftpWrongLogin},
		{s3dWith(cfg, "secretAccessKey", "-----BEGIN PRIVATE KEY-----\nbm90IGEga2V5\n-----END PRIVATE KEY-----\n"), "read the SFTP private key: "},
		{s3dWith(cfg, "hostKey", sftpPublicKey(other)), sftpWrongHost},
		{s3dWith(cfg, "hostKey", "not a key"), "read the SFTP host key: "},
		{s3dWith(cfg, "endpoint", nil), "the SFTP server and username are required"},
		{s3dWith(cfg, "accessKeyId", nil), "the SFTP server and username are required"},
		{s3dWith(cfg, "secretAccessKey", nil), "an SFTP password or private key is required"},
		{s3dWith(cfg, "endpoint", "sftp.mcpe2e.invalid"), "connect to the SFTP server: "},
		{s3dWith(cfg, "endpoint", "sftp://"+srv.Endpoint), "connect to the SFTP server: "},
		// The root of the server belongs to root.
		{s3dWith(cfg, "prefix", "/no-such-folder"), "failed to upload the connection test file: create the folder /no-such-folder: "},
		{s3dWith(cfg, "type", "google_drive"), "connect Google Drive before saving the destination"},
	} {
		s3dWantFail(t, action, c.change, false, "400", c.want)
	}
	s3dWantFail(t, action, s3dWith(cfg, "type", "ftp"), false, "type")
	if left := s3dSearch(t, Str(cfg, "name")); len(left) != 0 {
		t.Fatalf("%s saved %v", action, left)
	}
}

// sftpCreate saves the destination without a host key, which Arcane then
// fills in, and checks that the folder exists and holds nothing.
func sftpCreate(t *T, srv *sftpServer, cfg map[string]any, folder string) string {
	t.Helper()
	s3dWantFail(t, "s3_destination.create", s3dWith(cfg, "secretAccessKey", "wrong"), false, "400", sftpWrongLogin)
	d := s3dCreate(t, cfg)
	if Str(d, "type") != "sftp" || Str(d, "hostKey") != srv.HostKey || Str(d, "prefix") != sftpRoot+"/"+folder || Str(d, "bucket") != "" ||
		Str(d, "endpoint") != srv.Endpoint || Str(d, "accessKeyId") != sftpUser || d["secretConfigured"] != true {
		t.Fatalf("s3_destination.create of an SFTP destination = %v", d)
	}
	if left := srv.files(folder); len(left) != 0 {
		t.Fatalf("the connection tests left %v on the server", left)
	}
	return Str(d, "id")
}

// sftpSaved reads the destination back, tests it and lists it beside one
// with a private key and a folder below the user's own.
func sftpSaved(t *T, srv *sftpServer, id string, cfg map[string]any) {
	t.Helper()
	got := t.Must("s3_destination.get", map[string]any{"id": id})
	s3dNoSecret(t, "s3_destination.get", got)
	if Str(got, "type") != "sftp" || Str(got, "hostKey") != srv.HostKey {
		t.Fatalf("s3_destination.get = %v", got)
	}
	// With only id the answer holds no host key.
	if res := t.Must("s3_destination.test", map[string]any{"id": id}); Str(res, "message") != s3dConnectionOK || Str(res, "hostKey") != "" {
		t.Fatalf("s3_destination.test of the saved settings = %v", res)
	}
	body := s3dWith(cfg, "id", id, "hostKey", srv.HostKey, "secretAccessKey", nil)
	if res := t.Must("s3_destination.test", body); Str(res, "message") != s3dConnectionOK || Str(res, "hostKey") != srv.HostKey {
		t.Fatalf("s3_destination.test with equal settings and the stored password = %v", res)
	}
	// A body without the host key is another connection.
	s3dWantFail(t, "s3_destination.test", s3dWith(body, "hostKey", nil), false, "400", s3dReenter)

	relative := "rel-" + t.Surface[:3]
	key := s3dCreate(t, s3dWith(srv.destination(s3dName(t, "sftp-key"), "/"+relative), "prefix", relative+"/", "secretAccessKey", srv.UserKey, "hostKey", srv.HostKey))
	keyID := Str(key, "id")
	if Str(key, "prefix") != relative {
		t.Fatalf("the folder of a destination = %q, want %q", Str(key, "prefix"), relative)
	}
	srv.files(relative) // fails when the folder is not under the user's own
	if ids := s3dIDs(s3dSearch(t, s3dName(t, "sftp"))); len(ids) != 2 || !slices.Contains(ids, id) || !slices.Contains(ids, keyID) {
		t.Fatalf("s3_destination.list = %v, want %s and %s", ids, id, keyID)
	}
	t.MustConfirm("s3_destination.delete", map[string]any{"id": keyID})
}

// sftpSortType lists the surface's SFTP destination beside two S3 ones by type.
// Arcane answers in id order when it does not know the field, and no id can
// be the last of three in one order and the first in the other, so both
// orders hold only when the type decides.
func sftpSortType(t *T, s3 platformS3) {
	t.Helper()
	bucket := "mcpe2e-" + t.Surface[:3]
	for _, label := range []string{"sort-a", "sort-b"} {
		s3dCreate(t, s3.destination(s3dName(t, label), bucket, "s3dT-"+runID+"-"+t.Surface[:3]+"-"+label))
	}
	for order, want := range map[string][]string{"asc": {"s3", "s3", "sftp"}, "desc": {"sftp", "s3", "s3"}} {
		types := []string{}
		for _, d := range s3dSearch(t, s3dName(t, ""), "sort", "type", "order", order) {
			types = append(types, Str(d, "type"))
		}
		if !slices.Equal(types, want) {
			t.Fatalf("s3_destination.list sorted by type %s = %v, want %v", order, types, want)
		}
	}
}

// sftpUpdate checks a rename, the changes that need the password again (the
// folder among them, unlike an S3 prefix) and a new folder with it.
func sftpUpdate(t *T, srv *sftpServer, id, folder string) {
	t.Helper()
	const action = "s3_destination.update"
	renamed := s3dName(t, "sftp-renamed")
	if upd := t.Must(action, map[string]any{"id": id, "name": renamed}); Str(upd, "name") != renamed || Str(upd, "hostKey") != srv.HostKey {
		t.Fatalf("%s of the name = %v", action, upd)
	}
	moved := sftpRoot + "/" + folder + "/moved"
	for _, change := range []map[string]any{
		{"prefix": moved}, {"hostKey": ""}, {"accessKeyId": "other"}, {"endpoint": "sftp.mcpe2e.invalid"}, {"type": "s3"},
	} {
		s3dWantFail(t, action, s3dWith(change, "id", id), false, "400", s3dReenter)
	}
	upd := t.MustConfirm(action, map[string]any{"id": id, "prefix": moved, "secretAccessKey": sftpPassword})
	if Str(upd, "prefix") != moved || Str(upd, "type") != "sftp" || Str(upd, "hostKey") != srv.HostKey {
		t.Fatalf("%s of the folder with the password = %v", action, upd)
	}
}

// sftpUsage checks what a policy that stores on the destination locks: the
// folder, not the password.
func sftpUsage(t *T, id string) {
	t.Helper()
	vol := s3dName(t, "sftp-vol")
	t.Must("volume.create", map[string]any{"name": vol, "labels": map[string]any{platformLabel: runID}})
	platformCleanup(t, "volume.delete", map[string]any{"volumeName": vol, "force": true})
	platformCleanup(t, "volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}})
	t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{sftpPolicy(id)}})
	if res := t.Must("s3_destination.usage", map[string]any{"id": id}); res["inUse"] != true {
		t.Fatalf("s3_destination.usage with a policy storing on it = %v, want inUse true", res)
	}
	s3dWantFail(t, "s3_destination.delete", map[string]any{"id": id}, true, "409", "remote destination is in use")
	s3dWantFail(t, "s3_destination.update", map[string]any{"id": id, "prefix": sftpRoot, "secretAccessKey": sftpPassword}, true, "400", s3dLocked)
	t.MustConfirm("s3_destination.update", map[string]any{"id": id, "secretAccessKey": sftpPassword})
	t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}})
}

// sftpPolicy is a disabled volume backup policy that stores on destination
// id: it never runs, and marks the destination in use.
func sftpPolicy(id string) map[string]any {
	return map[string]any{"enabled": false, "schedule": "0 3 * * *", "retentionCount": 1, "localEnabled": true, "s3Enabled": true, "s3DestinationId": id}
}

// sftpHostKeyChange gives the server another host key: the saved destination
// refuses it until an update clears the host key, with the password, and
// saves the new one.
func sftpHostKeyChange(t *T, srv *sftpServer, id string) {
	t.Helper()
	fresh := srv.changeHostKey(t)
	s3dWantFail(t, "s3_destination.test", map[string]any{"id": id}, false, "400", sftpWrongHost)
	s3dWantFail(t, "s3_destination.update", map[string]any{"id": id, "name": s3dName(t, "sftp-again")}, false, "400", sftpWrongHost)
	s3dWantFail(t, "s3_destination.update", map[string]any{"id": id, "hostKey": ""}, false, "400", s3dReenter)
	upd := t.MustConfirm("s3_destination.update", map[string]any{"id": id, "hostKey": "", "secretAccessKey": sftpPassword})
	if Str(upd, "hostKey") != fresh {
		t.Fatalf("s3_destination.update that clears the host key = %v, want %s", upd, fresh)
	}
	t.Must("s3_destination.test", map[string]any{"id": id})
}

// sftpDelete deletes the destination and checks that a file in its folder
// stays.
func sftpDelete(t *T, srv *sftpServer, id, folder string) {
	t.Helper()
	srv.exec("echo kept > " + sftpRoot + "/" + folder + "/moved/kept.txt")
	if res := t.MustConfirm("s3_destination.delete", map[string]any{"id": id}); Str(res, "message") != s3dDeleted {
		t.Fatalf("s3_destination.delete = %v", res)
	}
	s3dWantFail(t, "s3_destination.get", map[string]any{"id": id}, false, "404", "remote destination not found")
	if left := srv.files(folder); !slices.Equal(left, []string{"./moved/kept.txt"}) {
		t.Fatalf("the folder of a deleted destination holds %v, want kept.txt alone", left)
	}
}

// TestS3DestinationV3_SFTPAgent saves an SFTP destination on manager a and
// uses it in a policy of its agent: Arcane copies the destination to the
// agent, which refuses an unknown one, usage on the manager does not see the
// policy, and delete does, and is refused.
func TestS3DestinationV3_SFTPAgent(t *testing.T) {
	srv := sftpShared(t)
	EachSurfaceWith(t, Options{Env: Agent}, func(t *T) {
		cfg := srv.destination(s3dName(t, "agent"), sftpRoot+"/agent-"+t.Surface[:3])
		if res := t.Must("s3_destination.test_configuration", cfg); Str(res, "hostKey") != srv.HostKey {
			t.Fatalf("s3_destination.test_configuration on manager a = %v", res)
		}
		created := t.Must("s3_destination.create", cfg)
		id := Str(created, "id")
		if id == "" || Str(created, "hostKey") != srv.HostKey {
			t.Fatalf("s3_destination.create on manager a = %v", created)
		}
		vol := s3dName(t, "agent-vol")
		platformCleanup(t, "volume.delete", map[string]any{"volumeName": vol, "force": true})
		platformCleanup(t, "s3_destination.delete", map[string]any{"id": id})
		platformCleanup(t, "volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}})

		t.Must("volume.create", map[string]any{"name": vol, "labels": map[string]any{platformLabel: runID}})
		set := platformList(t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{sftpPolicy(id)}}), "policies")
		if len(set) != 1 || Str(set[0], "s3DestinationId") != id || Str(set[0], "s3DestinationName") != Str(cfg, "name") {
			t.Fatalf("volume_backup.policy_update on the agent = %v, want one policy on %s", set, id)
		}
		if res := t.Must("s3_destination.usage", map[string]any{"id": id}); res["inUse"] != false {
			t.Fatalf("s3_destination.usage of a destination only the agent uses = %v, want inUse false", res)
		}
		s3dWantFail(t, "s3_destination.delete", map[string]any{"id": id}, true, "409", "remote destination is in use")
		t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}})
		// Manager a asks every environment before a delete, and other
		// scenarios have some that do not answer for a while.
		t.Eventually(3*time.Minute, "every environment of manager a to let the destination go", func() bool {
			res := t.Call("s3_destination.delete", map[string]any{"id": id}, true)
			if res.IsError && !strings.Contains(res.Text, "remote destination is in use") {
				t.Fatalf("s3_destination.delete on manager a: %s", res.Text)
			}
			return !res.IsError
		})
	})
}

// TestS3DestinationV3_Authorize checks what the Google Drive sign-in refuses.
// No call can succeed without a Google OAuth client and a person who signs in
// (test/e2e/untested.yaml). Google answers a client ID that does not exist
// with an error, and an estate without internet fails the same way.
func TestS3DestinationV3_Authorize(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		const action = "s3_destination.authorize"
		client := map[string]any{"accessKeyId": "mcpe2e-no-such-client.apps.googleusercontent.com", "secretAccessKey": "mcpe2e-no-secret"}
		s3dWantFail(t, action, s3dWith(client, "accessKeyId", nil), false, "accessKeyId")
		s3dWantFail(t, action, s3dWith(client, "secretAccessKey", ""), false, "secretAccessKey")
		s3dWantFail(t, action, client, false, "400", "failed to start the Google Drive sign-in: ")
		s3dWantFail(t, action, s3dWith(client, "deviceCode", "mcpe2e-no-device"), false, "400", "failed to finish the Google Drive sign-in: ")

		// A destination needs what a finished sign-in returns, not the
		// client's own secret.
		drive := s3dWith(client, "name", s3dName(t, "drive"), "type", "google_drive")
		s3dWantFail(t, "s3_destination.create", drive, false, "400", "connect Google Drive before saving the destination")
		s3dWantFail(t, "s3_destination.create", s3dWith(drive, "accessKeyId", ""), false, "400", "the Google OAuth client ID is required")
		if left := s3dSearch(t, s3dName(t, "drive")); len(left) != 0 {
			t.Fatalf("a refused Google Drive destination was saved: %v", left)
		}
	})
}
