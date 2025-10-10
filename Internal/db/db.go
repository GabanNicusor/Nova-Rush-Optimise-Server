package db

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/rs/zerolog"
)

// DB wraps the BadgerDB instance and a structured logger.
type DB struct {
	Badger *badger.DB
	Logger *zerolog.Logger
}

// Config holds BadgerDB initialization settings.
type Config struct {
	DataDir        string // Directory for LSM tree and value log
	SyncWrites     bool   // Enable for durability
	MemTableSize   int64  // Memory for metatables
	BlockCacheSize int64  // Memory for block cache
}

// New initializes a new BadgerDB instance with production settings.
// Accepts a zerolog.Logger for structured logging.
func New(cfg Config, logger *zerolog.Logger) (*DB, error) {
	if cfg.DataDir == "" {
		return nil, fmt.Errorf("data directory is required")
	}

	// Normalize and ensure the data directory exists
	cleanedDir := filepath.Clean(cfg.DataDir)
	absDir, err := filepath.Abs(cleanedDir)

	if err != nil {
		return nil, fmt.Errorf("failed to resolve absolute path: %w", err)
	}

	if err := os.MkdirAll(absDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create data directory %s: %w", absDir, err)
	}

	// Production-ready options for BadgerDB v4.8.0
	opts := badger.DefaultOptions(absDir).
		WithSyncWrites(cfg.SyncWrites).
		WithValueThreshold(1 << 20).            // 1MB threshold for LSM tree
		WithValueLogFileSize(256 << 20).        // 256MB value log files
		WithNumVersionsToKeep(1).               // Single version for space efficiency
		WithMemTableSize(cfg.MemTableSize).     // Tune memory usage
		WithBlockCacheSize(cfg.BlockCacheSize). // Cache for reads
		WithNumCompactors(4).                   // Parallel compaction
		WithCompactL0OnClose(true).             // Compact L0 on shutdown
		WithLogger(nil)                         // Disable Badger internal logs

	// Open BadgerDB
	bdg, err := badger.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("failed to open badger: %w", err)
	}

	db := &DB{
		Badger: bdg,
		Logger: logger,
	}

	// Start background GC routine
	go db.runGarbageCollection(0.5, 6*time.Hour)

	return db, nil
}

// Close safely closes the BadgerDB instance
func (db *DB) Close() error {
	return db.Badger.Close()
}

// runGarbageCollection periodically runs value log GC with structured logging
func (db *DB) runGarbageCollection(discardRatio float64, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for range ticker.C {
		err := db.Badger.RunValueLogGC(discardRatio)
		if err == nil {
			db.Logger.Info().Msg("Garbage collection completed successfully")
		} else if !errors.Is(err, badger.ErrNoRewrite) {
			db.Logger.Error().Err(err).Msg("Garbage collection failed")
		}
	}
}
