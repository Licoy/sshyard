package app

import (
	"errors"
	"log"
	"os"
	"time"

	"github.com/Licoy/sshyard/internal/ai/audit"
)

// Only start once storage and its saved settings are ready. Audit files
// belong to this device and need no credential store authorization.
func (a *App) startAuditRetention() {
	a.audit = audit.New(a.p.DataDir)
	a.auditWake = make(chan struct{}, 1)
	a.setAuditRetention(a.settings.AIAuditRetentionDays)
	ctx := a.cloudCtx
	a.auditWG.Go(func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-a.auditWake:
			}
			if ctx.Err() != nil {
				return
			}
			if err := a.audit.Prune(time.Now(), int(a.auditDays.Load())); err != nil {
				if path, ok := errors.AsType[*os.PathError](err); ok {
					err = path.Err
				}
				log.Printf("sshyard: audit cleanup failed: %v", err)
			}
		}
	})
}

// A pending wake covers all changes made before the worker reads the latest
// saved value. The UI never waits for a directory scan or a log write.
func (a *App) setAuditRetention(days int) {
	a.auditDays.Store(int32(days))
	select {
	case a.auditWake <- struct{}{}:
	default:
	}
}
