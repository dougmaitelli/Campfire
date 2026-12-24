package sftp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"

	pkg "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type testFiles struct {
	mu            sync.Mutex
	data, staging []byte
	calls         int
}

func (f *testFiles) Deploy(_ context.Context, _ string, d model.Deployment) (model.ConfigurationReceipt, error) {
	return model.ConfigurationReceipt{ServerID: d.ServerID}, nil
}
func (f *testFiles) Files(_ context.Context, node string, q model.FileRequest) (model.FileResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls++

	result := model.FileResult{ServerID: q.ServerID, Path: q.Path, Revision: "revision", Size: int64(len(f.data))}
	if node != "node" || q.ServerID != "game" {
		return result, os.ErrPermission
	}

	if q.Path != "world" {
		return result, &model.FileError{Code: "file_not_found", Message: "Missing"}
	}

	switch q.Operation {
	case "stat":
		if f.data == nil {
			return result, &model.FileError{Code: "file_not_found", Message: "Missing"}
		}

		result.Entries = []model.FileEntry{{Name: "world", Kind: "file", Size: result.Size, ModifiedAt: time.Now()}}
	case "upload.begin":
		f.staging = []byte{}
		result.UploadID = "upload"
	case "upload.chunk":
		end := q.Offset + int64(len(q.Data))
		if end > int64(len(f.staging)) {
			f.staging = append(f.staging, make([]byte, int(end)-len(f.staging))...)
		}

		copy(f.staging[q.Offset:], q.Data)
	case "upload.commit":
		f.data = f.staging
		f.staging = nil
	case "upload.cancel":
		f.staging = nil
	case "read.chunk":
		end := min(q.Offset+q.Size, int64(len(f.data)))
		result.Data = bytes.Clone(f.data[q.Offset:end])
	}

	return result, nil
}

func TestSFTPGatewayTransfersAndLiveTokenRevocation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	for _, item := range []any{
		&database.User{ID: 2, Username: "owner", RoleID: database.UserRole, CredentialVersion: 1},
		&database.Spark{ID: "node", Name: "Node", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		&database.Ember{ID: "ember", Name: "Game", Definition: model.Ember{Schema: 1, ID: "ember", Name: "Game"}},
		&database.Server{OwnerUserID: new(int64(2)), ID: "game", Name: "Game", SparkID: "node", EmberID: "ember", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
	} {
		if err := db.ORM().Omit("Role", "Spark", "Ember", "Server", "User").Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}

	auth := service.NewAuthService(repository.NewAuthRepository(db.ORM()))
	owner := service.Principal{UserID: 2, CredentialVersion: 1}

	token, raw, err := auth.CreateAPIToken(ctx, owner, "SFTP", 1, []model.PermissionID{"server.view", "server.files.delete"}, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}

	keyPath := filepath.Join(t.TempDir(), "host_key")

	key, err := HostKey(keyPath)
	if err != nil {
		t.Fatal(err)
	}

	same, err := HostKey(keyPath)
	if err != nil || !bytes.Equal(key.PublicKey().Marshal(), same.PublicKey().Marshal()) {
		t.Fatal("host key did not persist", err)
	}

	remote := &testFiles{}
	embers := service.NewEmberService(repository.NewEmberRepository(db.ORM()))
	deployment := &service.ServerLifecycleService{DeploymentService: service.DeploymentService{Servers: service.NewServerService(repository.NewServerRepository(db.ORM()), embers), Sparks: service.NewSparkService(repository.NewSparkRepository(db.ORM()), nil), Remote: remote}, MaxUploadBytes: 2 * model.FileLimit}
	gateway := &Server{Auth: auth, Lifecycle: deployment, Audit: repository.NewActivityRepository(db.ORM()), HostKey: key}
	listenConfig := net.ListenConfig{}

	listener, err := listenConfig.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	stopped := make(chan error, 1)
	go func() { stopped <- gateway.Serve(ctx, listener) }()

	defer func() {
		cancel()

		if err := <-stopped; err != nil {
			t.Error(err)
		}
	}()

	dial := func(secret string) (*ssh.Client, error) {
		return ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{User: "game", Auth: []ssh.AuthMethod{ssh.Password(secret)}, HostKeyCallback: ssh.FixedHostKey(key.PublicKey()), Timeout: 5 * time.Second})
	}

	_, restricted, err := auth.CreateAPIToken(ctx, owner, "read only", 1, []model.PermissionID{"server.view"})
	if err != nil {
		t.Fatal(err)
	}

	if conn, err := dial(restricted); err == nil {
		_ = conn.Close()

		t.Fatal("token without file access authenticated")
	}

	_, blocked, err := auth.CreateAPIToken(ctx, owner, "other network", 1, []model.PermissionID{"server.view", "server.files.read"}, "192.0.2.0/24")
	if err != nil {
		t.Fatal(err)
	}

	if c, err := dial(blocked); err == nil {
		_ = c.Close()

		t.Fatal("SFTP accepted a disallowed peer")
	}

	connection, err := dial(raw)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = connection.Close() }()

	client, err := pkg.NewClient(connection)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = client.Close() }()

	// Lose the transport, not just the file handle: a normal CLOSE publishes.
	broken, err := dial(raw)
	if err != nil {
		t.Fatal(err)
	}

	uploader, err := pkg.NewClient(broken)
	if err != nil {
		t.Fatal(err)
	}

	beforeCreate := time.Now().Truncate(time.Second)

	partialUpload, err := uploader.Create("/world")
	if err != nil {
		t.Fatal(err)
	}

	created, err := partialUpload.Stat()
	if err != nil || created.ModTime().Before(beforeCreate) || created.ModTime().After(time.Now()) {
		t.Fatal("invalid creation time on the write handle", created, err)
	}

	data := bytes.Repeat([]byte{42}, 2*model.FileLimit-3)

	const prefix = 321
	if _, err = partialUpload.Write(data[:prefix]); err != nil {
		t.Fatal(err)
	}

	written, err := partialUpload.Stat()
	if err != nil || written.ModTime().Before(created.ModTime()) || written.ModTime().After(time.Now()) {
		t.Fatal("invalid write handle mtime after write", written, err)
	}

	_ = broken.Close()
	_ = uploader.Close()
	awaitCheckpoint := func(t *testing.T, c *pkg.Client) *pkg.File {
		t.Helper()

		deadline := time.Now().Add(5 * time.Second)

		for {
			f, err := c.OpenFile("/world", os.O_WRONLY)
			if err == nil {
				info, err := f.Stat()
				if err != nil || info.Size() != prefix {
					t.Fatal("wrong write handle size", info, err)
				}

				return f
			}

			if time.Now().After(deadline) {
				t.Fatal("checkpoint not available", err)
			}

			time.Sleep(10 * time.Millisecond)
		}
	}

	rejected := awaitCheckpoint(t, client)
	if _, err := rejected.WriteAt([]byte("bad"), 0); err == nil {
		t.Fatal("accepted offset below checkpoint")
	}

	if err := rejected.Close(); err == nil {
		t.Fatal("closed rejected resume successfully")
	}

	retry := awaitCheckpoint(t, client)

	restored, err := retry.Stat()
	if err != nil || !restored.ModTime().Equal(written.ModTime()) {
		t.Fatal("rejected resume changed checkpoint mtime", restored, err)
	}

	_ = retry.Close()
	// Even a second token for the same account cannot discover the staged size.
	_, otherSecret, err := auth.CreateAPIToken(ctx, owner, "another credential", 1, []model.PermissionID{"server.view", "server.files.read"})
	if err != nil {
		t.Fatal(err)
	}

	otherConn, err := dial(otherSecret)
	if err != nil {
		t.Fatal(err)
	}

	other, err := pkg.NewClient(otherConn)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := other.Stat("/world"); !os.IsNotExist(err) {
		t.Fatal("checkpoint leaked to another credential", err)
	}

	if f, err := other.OpenFile("/world", os.O_WRONLY); err == nil {
		_ = f.Close()

		t.Fatal("another credential claimed checkpoint")
	}

	_ = other.Close()
	_ = otherConn.Close()
	// A newly created destination invalidates an upload begun against absence.
	remote.mu.Lock()
	remote.data = []byte("replacement")
	remote.mu.Unlock()

	if f, err := client.OpenFile("/world", os.O_WRONLY); err == nil {
		_ = f.Close()

		t.Fatal("accepted changed destination")
	}

	remote.mu.Lock()
	remote.data = nil
	remote.mu.Unlock()

	if f, err := client.Open("/world"); err == nil {
		_ = f.Close()

		t.Fatal("partial file was published")
	}

	file := awaitCheckpoint(t, client)
	if _, err := client.Stat("/world"); !os.IsNotExist(err) {
		t.Fatal("open writer leaked checkpoint through path stat", err)
	}

	if _, err := client.OpenFile("/world", os.O_WRONLY); err == nil {
		t.Fatal("checkpoint claimed twice")
	}

	// More disjoint spans than the download audit tracks, followed by a fill.
	for i := 1; i <= 65; i++ {
		at := prefix + 2*i
		if _, err := file.WriteAt(data[at:at+1], int64(at)); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := file.WriteAt(data[prefix:], prefix); err != nil {
		t.Fatal(err)
	}

	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	file, err = client.Open("/world")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("profile key requires the matching account and remains revocable", func(t *testing.T) {
		identity := filepath.Join(t.TempDir(), "client")

		signer, err := HostKey(identity)
		if err != nil {
			t.Fatal(err)
		}

		addKey := func(signer ssh.Signer, name string) int64 {
			t.Helper()

			item, err := auth.AddSSHKey(ctx, owner, name, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))))
			if err != nil {
				t.Fatal(err)
			}

			return item.ID
		}
		first := addKey(signer, "laptop")

		dialKey := func(username string, k ssh.Signer) (*ssh.Client, error) {
			return ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{User: username, Auth: []ssh.AuthMethod{ssh.PublicKeys(k)}, HostKeyCallback: ssh.FixedHostKey(key.PublicKey()), Timeout: 5 * time.Second})
		}
		rejected := func(username string, k ssh.Signer) {
			t.Helper()

			if c, err := dialKey(username, k); err == nil {
				_ = c.Close()

				t.Fatal("unexpected key login", username)
			}
		}
		rejected("other+game", signer)
		rejected("owner+game", key)
		rejected("owner+missing", signer)

		c, err := dialKey("owner+game", signer)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = c.Close() }()

		files, err := pkg.NewClient(c)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = files.Close() }()

		if _, err := files.Stat("/world"); err != nil {
			t.Fatal(err)
		}

		t.Run("OpenSSH reput and reget", func(t *testing.T) {
			tool, err := exec.LookPath("sftp")
			if err != nil {
				t.Skip("OpenSSH sftp not installed")
			}

			interruptUpload := func(published []byte) {
				t.Helper()

				interrupted, err := dialKey("owner+game", signer)
				if err != nil {
					t.Fatal(err)
				}

				up, err := pkg.NewClient(interrupted)
				if err != nil {
					t.Fatal(err)
				}
				// The eventual download must come from the resumed staging file, not
				// from the original published copy if the client skipped the upload.
				remote.mu.Lock()
				remote.data = published
				remote.mu.Unlock()

				w, err := up.Create("/world")
				if err != nil {
					t.Fatal(err)
				}

				if _, err = w.Write(data[:prefix]); err != nil {
					t.Fatal(err)
				}

				_ = interrupted.Close()
				_ = up.Close()
			}
			interruptUpload([]byte("old published copy"))

			paused := awaitCheckpoint(t, files)

			published, err := files.Open("/world")
			if err != nil {
				t.Fatal(err)
			}

			for _, stat := range []func() (os.FileInfo, error){published.Stat, func() (os.FileInfo, error) { return files.Stat("/world") }} {
				info, err := stat()
				if err != nil || info.Size() != int64(len("old published copy")) {
					t.Fatal("published stat used checkpoint size", info, err)
				}
			}

			_ = published.Close()
			dir := t.TempDir()

			_, port, err := net.SplitHostPort(listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}

			for name, body := range map[string][]byte{"original": data, "download": data[:prefix], "known_hosts": []byte("[127.0.0.1]:" + port + " " + string(ssh.MarshalAuthorizedKey(key.PublicKey())))} {
				if err := os.WriteFile(filepath.Join(dir, name), body, 0600); err != nil {
					t.Fatal(err)
				}
			}

			commandCtx, stop := context.WithTimeout(ctx, 15*time.Second)
			defer stop()

			runBatch := func(commands string) ([]byte, error) {
				cmd := exec.CommandContext(commandCtx, tool, "-F", "/dev/null", "-b", "-", "-o", "IdentitiesOnly=yes", "-o", "UserKnownHostsFile="+filepath.Join(dir, "known_hosts"), "-i", identity, "-P", port, "owner+game@127.0.0.1")
				cmd.Dir = dir

				cmd.Stdin = strings.NewReader(commands)

				return cmd.CombinedOutput()
			}
			if out, err := runBatch("get /world before-resume\n"); err != nil {
				t.Fatalf("download during open resume: %v: %s", err, out)
			}

			_ = paused.Close()

			if out, err := runBatch("reput original /world\n"); err == nil {
				t.Fatal("OpenSSH path-size mismatch silently accepted", string(out))
			}

			_ = awaitCheckpoint(t, files).Close()
			if output, err := runBatch("put original /world\nreget /world download\n"); err != nil {
				t.Fatalf("%v: %s", err, output)
			}

			old, err := os.ReadFile(filepath.Join(dir, "before-resume"))
			if err != nil || string(old) != "old published copy" {
				t.Fatal("checkpoint changed published download", err)
			}

			got, err := os.ReadFile(filepath.Join(dir, "download"))
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal("resumed download differs", err)
			}
			// A path-first client can safely resume when its offset is correct.
			interruptUpload(bytes.Repeat([]byte{'x'}, prefix))

			_ = awaitCheckpoint(t, files).Close()
			if out, err := runBatch("reput original /world\nget /world resumed\n"); err != nil {
				t.Fatalf("same-path reput: %v: %s", err, out)
			}

			got, err = os.ReadFile(filepath.Join(dir, "resumed"))
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal("same-path reput did not publish staged bytes", err)
			}
		})

		second := addKey(key, "desktop")

		if err := auth.RevokeSSHKey(ctx, owner, first); err != nil {
			t.Fatal(err)
		}

		if _, err := files.Stat("/world"); err == nil {
			t.Fatal("revoked key still authorized open session")
		}

		rejected("owner+game", signer)

		other, err := dialKey("owner+game", key)
		if err != nil {
			t.Fatal("remaining key refused", err)
		}

		_ = other.Close()

		if err := auth.RevokeSSHKey(ctx, owner, second); err != nil {
			t.Fatal(err)
		}

		rejected("owner+game", key)
	})

	readToken, readSecret, err := auth.CreateAPIToken(ctx, owner, "file reader", 1, []model.PermissionID{accessperm.ServerView, accessperm.ServerFilesRead})
	if err != nil {
		t.Fatal(err)
	}

	readConnection, err := dial(readSecret)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = readConnection.Close() }()

	reader, err := pkg.NewClient(readConnection)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = reader.Close() }()

	readFile, err := reader.Open("/world")
	if err != nil {
		t.Fatal(err)
	}

	readData, err := io.ReadAll(readFile)
	if err != nil || !bytes.Equal(readData, data) {
		t.Fatal("read-only SFTP failed", err)
	}

	_ = readFile.Close()
	if created, err := reader.Create("/blocked"); err == nil {
		_ = created.Close()

		t.Fatal("read-only SFTP created a file")
	}

	if err := reader.Chmod("/world", 0o600); err == nil {
		t.Fatal("read-only SFTP changed permissions")
	}

	if err := reader.Mkdir("/blocked-directory"); err == nil {
		t.Fatal("read-only SFTP created a directory")
	}

	if err := reader.Remove("/world"); err == nil {
		t.Fatal("read-only SFTP deleted a file")
	}

	read, err := io.ReadAll(file)
	if err != nil || !bytes.Equal(read, data) {
		t.Fatal("SFTP data changed", err, len(read))
	}

	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	file, err = client.Open("/world")
	if err != nil {
		t.Fatal(err)
	}

	gapped, err := client.Create("/world")
	if err != nil {
		t.Fatal(err)
	}

	if _, err = gapped.WriteAt([]byte{1}, 2); err != nil {
		t.Fatal(err)
	}

	if err = gapped.Close(); err == nil {
		t.Fatal("published a gapped upload")
	}

	tooLarge, err := client.Create("/world")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := tooLarge.Write(make([]byte, 2*model.FileLimit+1)); err == nil {
		t.Fatal("SFTP ignored the configured upload limit")
	}

	_ = tooLarge.Close()

	if err := auth.RevokeAPIToken(ctx, owner, token.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := file.Read(make([]byte, 10)); err == nil {
		t.Fatal("revoked token read from an open handle")
	}

	_ = file.Close()

	partial, err := reader.Open("/world")
	if err != nil {
		t.Fatal(err)
	}

	for _, offset := range []int64{int64(len(data)), int64(len(data)) + 10} {
		if n, err := partial.ReadAt(make([]byte, 1), offset); n != 0 || !errors.Is(err, io.EOF) {
			t.Fatalf("read at offset %d: got %d, %v; want EOF", offset, n, err)
		}
	}
	// This Spark fixture still returns bytes after the file size changes.
	remote.mu.Lock()
	remote.data = remote.data[:len(data)-1]
	remote.mu.Unlock()

	if n, err := partial.ReadAt(make([]byte, 1), 0); n != 0 || err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("accepted inconsistent chunk: got %d, %v", n, err)
	}

	if err := partial.Close(); err != nil {
		t.Fatal(err)
	}

	var audits int64
	if err := db.ORM().Model(&database.AuditEvent{}).Where("api_token_id = ? AND action = 'server.files.sftp.upload.commit' AND outcome = ?", token.ID, audit.Succeeded).Count(&audits).Error; err != nil || audits != 1 {
		t.Fatal("missing canonical token-attributed SFTP audit", audits, err)
	}

	for _, check := range []struct {
		action  string
		outcome audit.Outcome
		tokenID int64
		count   int64
	}{
		{"server.files.sftp.download", audit.Succeeded, readToken.ID, 1},
		{"server.files.sftp.download", audit.Interrupted, readToken.ID, 1},
		{"server.files.sftp.download", audit.Succeeded, token.ID, 1},
		{"server.files.sftp.download", audit.Interrupted, token.ID, 1},
		// pkg/sftp Remove tries both REMOVE and RMDIR after a rejection.
		{"server.files.sftp.delete", audit.Failed, readToken.ID, 2},
		{"server.files.sftp.mkdir", audit.Failed, readToken.ID, 1},
		{"server.files.sftp.upload.chunk", audit.Succeeded, token.ID, 0},
		{"server.files.sftp.read.chunk", audit.Succeeded, readToken.ID, 0},
	} {
		var count int64
		if err := db.ORM().Model(&database.AuditEvent{}).Where("action = ? AND outcome = ? AND api_token_id = ?", check.action, check.outcome, check.tokenID).Count(&count).Error; err != nil || count != check.count {
			t.Fatalf("audit %+v: count %d, error %v", check, count, err)
		}
	}

	var invalid int64
	if err := db.ORM().Model(&database.AuditEvent{}).Where("outcome NOT IN ?", []audit.Outcome{audit.Pending, audit.Succeeded, audit.Failed, audit.Interrupted}).Count(&invalid).Error; err != nil || invalid != 0 {
		t.Fatal("noncanonical SFTP outcome", invalid, err)
	}

	if err := db.ORM().Migrator().DropTable(&database.AuditEvent{}); err != nil {
		t.Fatal(err)
	}

	if opened, err := reader.Open("/world"); err == nil {
		_ = opened.Close()

		t.Fatal("download opened without durable audit intent")
	}
}
