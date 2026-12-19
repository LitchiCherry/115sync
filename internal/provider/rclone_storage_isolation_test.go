package provider_test

import (
	"sync"
	"testing"
	"time"

	"github.com/rclone/rclone/fs"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

func TestRcloneStorageIgnoresWritesToDeletedSections(t *testing.T) {
	storage := provider.NewSQLiteConfigStorage()
	storage.Install()
	const section = "retired-provider-section"
	if err := storage.SetSection(section, map[string]string{"token": "initial"}, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { storage.DeleteSection(section) })
	storage.SetDefaultPersist(func(string, map[string]string) error {
		t.Error("a late write to a retired section invoked a persistence callback")
		return nil
	})
	storage.DeleteSection(section)

	if err := fs.ConfigFileSet(section, "token", "late-rclone-refresh"); err != nil {
		t.Fatal(err)
	}
	storage.SetValue(section, "token", "late-delta-refresh")
	if fs.ConfigFileHasSection(section) || storage.HasSection(section) {
		t.Error("a late refresh recreated a deleted section")
	}
}

func TestRcloneStorageOrdersCredentialCallbacksPerSection(t *testing.T) {
	storage := provider.NewSQLiteConfigStorage()
	storage.Install()
	const section = "ordered-credential-callbacks"
	entered, release, completed, otherCompleted := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	updates := make(chan string, 2)
	if err := storage.SetSection(section, map[string]string{"token": "initial"}, func(_ string, snapshot map[string]string) error {
		value := snapshot["token"]
		if value == "first-update" {
			close(entered)
			<-release
		}
		updates <- value
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	other := section + "-other"
	if err := storage.SetSection(other, map[string]string{"token": "initial"}, nil); err != nil {
		storage.DeleteSection(section)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		storage.DeleteSection(other)
		storage.DeleteSection(section)
	})

	go storage.SetValue(section, "token", "first-update")
	<-entered
	go func() {
		storage.SetValue(section, "token", "second-update")
		close(completed)
	}()
	go func() {
		storage.SetValue(other, "token", "independent-update")
		close(otherCompleted)
	}()
	select {
	case <-otherCompleted:
	case <-time.After(2 * time.Second):
		t.Error("blocked callback prevented an independent section from updating")
	}
	select {
	case <-completed:
		t.Error("a second callback completed ahead of the first")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-completed:
	case <-time.After(2 * time.Second):
		t.Fatal("credential writes did not finish")
	}
	if first, second := <-updates, <-updates; first != "first-update" || second != "second-update" {
		t.Errorf("credential callbacks ran out of order: %q, %q", first, second)
	}
}

func TestRcloneStorageWaitsForCredentialCallbackBeforeReplacingSection(t *testing.T) {
	storage := provider.NewSQLiteConfigStorage()
	storage.Install()
	const section = "replace-credential-section"
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	releaseCallback := sync.OnceFunc(func() { close(release) })
	defer releaseCallback()
	if err := storage.SetSection(section, map[string]string{"token": "original"}, func(string, map[string]string) error {
		close(entered)
		<-release
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { storage.DeleteSection(section) })
	go func() {
		defer close(done)
		storage.SetValue(section, "token", "refresh")
	}()
	<-entered

	replacing, replaced := make(chan struct{}), make(chan error, 1)
	go func() {
		close(replacing)
		replaced <- storage.SetSection(section, map[string]string{"token": "replacement"}, nil)
	}()
	<-replacing
	select {
	case err := <-replaced:
		t.Fatalf("replacement completed before the previous callback: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if value, _ := fs.ConfigFileGet(section, "token"); value != "refresh" {
		t.Errorf("rclone saw %q while the old callback was still running", value)
	}
	releaseCallback()
	select {
	case err := <-replaced:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("replacement did not finish after the callback was released")
	}
	<-done
	if value, _ := fs.ConfigFileGet(section, "token"); value != "replacement" {
		t.Errorf("rclone saw %q after the replacement", value)
	}
}
