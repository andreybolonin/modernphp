package build

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func publish(ctx context.Context, stage, output string) error {
	lock, err := os.OpenFile(filepath.Join(output, ".publish.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	timer := time.NewTicker(50 * time.Millisecond)
	defer timer.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}

	generation := filepath.Join(output, "generation-"+filepath.Base(stage))
	if _, err := os.Lstat(generation); err == nil {
		return fmt.Errorf("generation already exists: %s", generation)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(stage, generation); err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			os.RemoveAll(generation)
		}
	}()
	link := generation + ".link"
	if err := os.Symlink(filepath.Base(generation), link); err != nil {
		return err
	}
	defer os.Remove(link)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(link, filepath.Join(output, "current")); err != nil {
		return err
	}
	published = true
	return nil
}
