package balance

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

const balanceLifetime = 24 * time.Hour

func discardExpired(state *State, now time.Time) {
	if state.UpdatedAt != nil && !state.UpdatedAt.Add(balanceLifetime).After(now) {
		state.Result = nil
		state.UpdatedAt = nil
	}
}

func (s *Service) Prune(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.rows {
		discardExpired(&entry.state, now)
		if entry.state.CheckedAt != nil && !entry.state.CheckedAt.Add(balanceLifetime).After(now) {
			entry.state.Error = ""
			entry.state.CheckedAt = nil
			entry.state.Status = ""
		}
		if now.Sub(entry.manualAt) >= manualCooldown {
			entry.manualAt = time.Time{}
		}
	}
}

// 不创建磁盘缓存。仅在已有的插件专用目录中清理符合命名规则的遗留临时文件。
var cacheFileName = regexp.MustCompile(`^cpa-provider-balance-[0-9a-f]{32}\.(cache|tmp)$`)

func pruneCacheFiles(root string, now time.Time) error {
	const directoryFlags = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	rootFD, err := syscall.Open(root, directoryFlags, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(rootFD)
	baseFD, err := syscall.Openat(rootFD, ".cache", directoryFlags, 0)
	if err != nil {
		return cacheDirectoryError(err)
	}
	defer syscall.Close(baseFD)
	dirFD, err := syscall.Openat(baseFD, "cpa-provider-balance", directoryFlags, 0)
	if err != nil {
		return cacheDirectoryError(err)
	}
	dir := os.NewFile(uintptr(dirFD), filepath.Join(root, ".cache", "cpa-provider-balance"))
	defer dir.Close()
	var firstErr error
	for {
		files, err := dir.ReadDir(128)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		for _, file := range files {
			if !cacheFileName.MatchString(file.Name()) || !file.Type().IsRegular() {
				continue
			}
			err := removeExpiredFile(dirFD, file.Name(), now)
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func cacheDirectoryError(err error) error {
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) {
		return nil
	}
	return err
}

func removeExpiredFile(dirFD int, name string, now time.Time) error {
	fd, err := syscall.Openat(dirFD, name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return cacheDirectoryError(err)
	}
	f := os.NewFile(uintptr(fd), name)
	info, err := f.Stat()
	f.Close()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || now.Sub(info.ModTime()) < balanceLifetime {
		return nil
	}
	// 使用已打开目录的描述符，目录被替换为符号链接时也不会删除外部文件。
	err = syscall.Unlinkat(dirFD, name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
