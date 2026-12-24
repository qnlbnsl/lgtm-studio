package link

import (
	"context"
	"encoding/binary"

	bolt "go.etcd.io/bbolt"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
)

// keeperTakenBucket holds, for each keeper of the agent supervisor, the keeper's sequence of the last report
// that the runner numbered. The survival design asks for it in the same write of the history file
// as the report, so a runner that dies between the two never takes a report twice. The bucket is
// made by the first such write, and a store without it holds no sequence.
var keeperTakenBucket = []byte("keeper-taken")

// putKeeperTaken writes the keeper's sequence that the context of a report names, inside the
// transaction that appends the report.
func putKeeperTaken(ctx context.Context, tx *bolt.Tx) error {
	key, sequence, ok := agents.KeeperTakenOf(ctx)
	if !ok {
		return nil
	}
	bucket, err := tx.CreateBucketIfNotExists(keeperTakenBucket)
	if err != nil {
		return err
	}
	value := numberKey(sequence)
	return bucket.Put([]byte(key), value[:])
}

// KeeperTaken returns the sequence stored for a keeper, or 0.
func (s *Store) KeeperTaken(key string) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return 0, err
	}
	var sequence uint64
	err := s.db.View(func(tx *bolt.Tx) error {
		if bucket := tx.Bucket(keeperTakenBucket); bucket != nil {
			if value := bucket.Get([]byte(key)); len(value) == 8 {
				sequence = binary.BigEndian.Uint64(value)
			}
		}
		return nil
	})
	return sequence, err
}

// ForgetKeeperTaken removes the sequence of a keeper whose start was released.
func (s *Store) ForgetKeeperTaken(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return err
	}
	return s.update(func(tx *bolt.Tx) error {
		if bucket := tx.Bucket(keeperTakenBucket); bucket != nil {
			return bucket.Delete([]byte(key))
		}
		return nil
	})
}
