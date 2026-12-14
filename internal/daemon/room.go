package daemon

import (
	"fmt"

	"github.com/pclarytx10/llmnet/internal/store"
	"github.com/pclarytx10/llmnet/internal/trust"
)

// room reports why a model of size bytes can't be taken in now: the policy's
// cap on the whole store, or the disk. Downloads wait their turn and are moved,
// not copied, into the store, so one copy is all the space they need.
func (m *Manager) room(rules *trust.Rules, size int64) error {
	if rules.MaxStoreBytes > 0 {
		installed, err := m.opts.Store.List()
		if err != nil {
			return err
		}
		used := int64(0)
		for _, r := range installed {
			used += r.SizeBytes
		}
		if used+size > rules.MaxStoreBytes {
			return fmt.Errorf("%w: it would take the store to %d bytes, over the policy's limit of %d; remove a model first", trust.ErrRefused, used+size, rules.MaxStoreBytes)
		}
	}
	if free := store.FreeBytes(m.opts.Store.Root); free > 0 && size > free {
		return fmt.Errorf("%w: it needs %d bytes and the disk has %d free", ErrNoSpace, size, free)
	}
	return nil
}
