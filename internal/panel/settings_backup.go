package panel

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Reuse the import/export format. Do not copy credentials, subscriptions,
// profiles or the panel directory to a removable FAT filesystem.
const settingsDir = "darkls-vpn-backups"

func backupName(day time.Weekday) string { return fmt.Sprintf("settings-%d.json", day) }
func latestBackup(base string) int64 {
	var last int64
	for day := time.Sunday; day <= time.Saturday; day++ {
		st, err := os.Lstat(filepath.Join(base, settingsDir, backupName(day)))
		if err == nil && st.Mode().IsRegular() {
			last = max(last, st.ModTime().Unix())
		}
	}
	return last
}
func saveSettings(base string, now time.Time, st State) error {
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.Mkdir(settingsDir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := root.Lstat(settingsDir)
	if err != nil || !info.IsDir() {
		return errors.New("проверьте каталог копий на USB")
	}
	dir, err := root.OpenRoot(settingsDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	name := backupName(now.Weekday())
	if old, e := dir.Lstat(name); e == nil {
		if !old.Mode().IsRegular() {
			return errors.New("неверный тип файла копии")
		}
		if old.ModTime().Format(time.DateOnly) == now.Format(time.DateOnly) {
			return nil
		}
	}
	tmp := name + ".tmp"
	_ = dir.Remove(tmp)
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	_, err = f.Write(jsonBytes(st))
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return dir.Rename(tmp, name)
}
func (s *Server) backupTick() {
	now := time.Now()
	if now.Year() < 2025 || !s.preferences().USBBackup || !coreUSBMounted() || !s.mutation.TryLock() {
		return
	}
	defer s.mutation.Unlock()
	if updateBusy() || s.pendingRecovery() || coreJobActive(s.coreJob()) || !s.preferences().USBBackup {
		return
	}
	unlock, err := s.pause()
	if err != nil {
		return
	}
	defer unlock()
	st, err := s.state()
	if err == nil {
		err = saveSettings(coreUSB, now, st)
	}
	if err != nil {
		appendEvent("backup_error", "Не удалось записать копию настроек на USB")
	}
}
