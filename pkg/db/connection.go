package db

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/config"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// sharedDB holds the one process-wide connection pool. ConnectDatabase is called
// ~10 times at startup (main + InitializeApi + each nudge/notification/digest
// initializer); without this guard each call opened its OWN pool of up to 20
// connections (~200 per process), which exhausted the managed Postgres'
// connection slots (SQLSTATE 53300), especially during a deploy when old+new
// instances overlap. Caching one pool keeps the whole process at <=
// SetMaxOpenConns, and also avoids re-running migrations/seeding on every call.
var (
	sharedDBMu sync.Mutex
	sharedDB   *gorm.DB
)

// ConnectDatabase returns the process-wide GORM pool, creating and initialising
// it (pool config, migrations, triggers, search indexes, baseline seeds) on the
// first call and returning the same instance thereafter.
func ConnectDatabase(cfg config.Config) (*gorm.DB, error) {
	sharedDBMu.Lock()
	defer sharedDBMu.Unlock()
	if sharedDB != nil {
		return sharedDB, nil
	}

	// When a CA cert is configured (e.g. managed Postgres on DigitalOcean),
	// require a verified TLS connection. Otherwise fall back to sslmode=disable
	// so local dev against a plain Postgres still connects.
	dsn := fmt.Sprintf("host=%s user=%s dbname=%s port=%s password=%s", cfg.DBHost, cfg.DBUser, cfg.DBName, cfg.DBPort, cfg.DBPassword)
	if cfg.DBSSLRootCert != "" {
		dsn += fmt.Sprintf(" sslmode=verify-full sslrootcert=%s", cfg.DBSSLRootCert)
	} else {
		dsn += " sslmode=disable"
	}

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		SkipDefaultTransaction: true,
		// Silence GORM's internal "insufficient arguments" logger formatting
		// bugs that appear during AutoMigrate schema checks on some Postgres
		// versions.  Warnings and errors from our own code still use log.Printf.
		//
		// IgnoreRecordNotFoundError is required here: gorm.ErrRecordNotFound is
		// a routine, expected outcome for plenty of First()/Find() lookups in
		// this codebase (e.g. "does this shop have a referral yet?"), and every
		// call site already handles it via errors.Is(err, gorm.ErrRecordNotFound).
		// Without this flag GORM logs each one as an [error] line with a full
		// query dump, flooding production logs with noise for normal,
		// already-handled misses.
		Logger: gormlogger.New(log.New(os.Stdout, "\r\n", log.LstdFlags), gormlogger.Config{
			LogLevel:                  gormlogger.Error,
			IgnoreRecordNotFoundError: true,
		}),
	})

	if err != nil {
		return nil, err
	}

	// configure underlying sql.DB for connection pooling
	sqlDB, err := db.DB()
	if err == nil {
		// The managed DigitalOcean Postgres allows only a few dozen
		// connections, shared with ai-service and other jobs. 240 exhausted
		// it ("remaining connection slots are reserved", SQLSTATE 53300).
		sqlDB.SetMaxOpenConns(20)
		// keep a few connections idle for quick bursts
		sqlDB.SetMaxIdleConns(10)
		// recycle connections periodically (avoid stale network state)
		sqlDB.SetConnMaxLifetime(30 * time.Minute)
		sqlDB.SetConnMaxIdleTime(5 * time.Minute)

		// verify connectivity with a short timeout
		pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = sqlDB.PingContext(pingCtx) // record error if necessary
	}

	// run versioned migrations (fail-fast on any error or dirty state)
	if err := RunMigrations(db); err != nil {
		return nil, fmt.Errorf("database migration failed: %w", err)
	}

	// setup the triggers
	if err := SetUpDBTriggers(db); err != nil {
		log.Printf("Warning: failed to setup database triggers: %v. Continuing without triggers.", err)
		// Don't return error - continue without triggers
	}

	// create search indexes (must run after AutoMigrate so tables exist)
	if err := SetupSearchIndexes(db); err != nil {
		log.Printf("Warning: failed to setup search indexes: %v. Continuing without search indexes.", err)
	}

	if err := saveAdmin(db, cfg.AdminEmail, cfg.AdminPassword); err != nil {
		log.Printf("Warning: failed to save admin: %v. Continuing without admin setup.", err)
		// Don't return error - continue without admin setup
	}

	if err := savePaymentMethods(db); err != nil {
		log.Printf("Warning: failed to save payment methods: %v. Continuing.", err)
	}

	if err := SeedCountries(db); err != nil {
		log.Printf("Warning: failed to seed countries: %v. Continuing.", err)
	}

	if err := SeedSubscriptionPlans(db); err != nil {
		log.Printf("Warning: failed to seed subscription plans: %v. Continuing.", err)
	}

	if err := SeedFreeTrialPlan(db); err != nil {
		log.Printf("Warning: failed to seed free trial plan: %v. Continuing.", err)
	}

	// Cache only after successful initialisation so a failed start isn't reused.
	sharedDB = db
	return db, nil
}
