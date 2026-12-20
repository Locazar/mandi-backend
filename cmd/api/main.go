package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/service/servicetypes"
	"github.com/rohit221990/mandi-backend/pkg/service/subattrs"
	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
	"github.com/rohit221990/mandi-backend/pkg/service/tablebooking"
	"github.com/rohit221990/mandi-backend/pkg/service/walkincheckin"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
	"github.com/rohit221990/mandi-backend/pkg/config"
	"github.com/rohit221990/mandi-backend/pkg/db"
	"github.com/rohit221990/mandi-backend/pkg/di"
	applogger "github.com/rohit221990/mandi-backend/pkg/logger"
	"github.com/rohit221990/mandi-backend/pkg/repository"
	notificationSvc "github.com/rohit221990/mandi-backend/pkg/service/notification"
	"github.com/rohit221990/mandi-backend/pkg/service/presence"
	"github.com/rohit221990/mandi-backend/pkg/usecase"
	usecaseinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/utils"
)

func main() {

	cfg, err := config.LoadConfig()

	if err != nil {
		log.Fatal("Error to load the config: ", err)
	}

	// Configure the customer-facing product-visibility gate (ships dark by default).
	repository.SetSubscriptionGateEnabled(cfg.SubscriptionGateEnabled)

	// Configure best-effort relevance ranking on product search (ships dark by default).
	repository.SetSearchRankingEnabled(cfg.SearchRankingEnabled)

	// Configure the third-party image moderation check on uploads (disabled by default).
	utils.SetImageModerationEnabled(cfg.ImageModerationEnabled)
	utils.SetImageModerationCredentials(cfg.SightengineAPIUser, cfg.SightengineAPISecret)
	if cfg.ImageModerationEnabled && !utils.ImageModerationConfigured() {
		log.Println("WARN: IMAGE_MODERATION_ENABLED is on but SIGHTENGINE_API_USER / SIGHTENGINE_API_SECRET are not set; images are accepted without moderation")
	}

	// Configure the "scan photo -> draft listing" AI endpoint (ships dark by default).
	handler.SetAIListingSuggestionEnabled(cfg.AIListingSuggestionEnabled)

	// Initialise structured logger as early as possible so all subsequent
	// startup messages are captured in the same format.
	// LOG_LEVEL env: debug | info | warn | error (default: info)
	// APP_ENV env: development | production (default: production)
	applogger.Init(applogger.Config{
		Level:       os.Getenv("LOG_LEVEL"),
		Development: os.Getenv("APP_ENV") == "development",
		LogDir:      "logs",
		ServiceName: "mandi-backend",
	})
	defer applogger.Sync()

	// Connect to database and seed data
	dbConn, err := db.ConnectDatabase(cfg)
	if err != nil {
		log.Fatal("Failed to connect to database: ", err)
	}

	err = db.SeedProductItemFilters(dbConn)
	if err != nil {
		log.Printf("Warning: Failed to seed data: %v", err)
	}

	// Records when each seller/customer last used the app, from the
	// authenticated requests the apps already make on launch — no client change
	// and no app release needed. Throttled to one write per user per 15 minutes
	// and executed after the response, so it adds nothing to request latency.
	presence.Init(dbConn)
	// Sellable features: the admin's per-shop choices and subscription plans.
	shopfeatures.SetDefault(shopfeatures.New(dbConn))
	servicetypes.SetDefault(servicetypes.New(dbConn))
	// Seller specification fields, cached (cleared by admin attribute edits).
	subattrs.SetDefault(subattrs.New(dbConn))

	server, err := di.InitializeApi(cfg)
	if err != nil {
		log.Fatal("Failed to initialize the api: ", err)
	}

	if cfg.Security.EnableTLS || cfg.Security.RateLimitingEnabled || cfg.Security.BruteForceProtectionEnabled || cfg.Security.HSTSMaxAge > 0 {
		server.Engine.Use(middleware.SecurityHeadersMiddleware(cfg))
		server.Engine.Use(middleware.SecurityMiddleware(cfg))
	}

	// Start the Firestore watcher in the background.
	// It sends FCM push notifications when monitored document fields change.
	// Cancel the context on shutdown to stop all watcher goroutines cleanly.
	watcherCtx, cancelWatcher := context.WithCancel(context.Background())

	notifUC, initErr := di.InitializeNotificationUseCase(cfg)
	if initErr != nil {
		log.Printf("Warning: Could not initialize notification use-case for Firestore watcher: %v", initErr)
		cancelWatcher()
	} else {
		// nil rules → uses the four default e-commerce rules
		if startErr := notifUC.StartFirestoreWatcher(watcherCtx, nil); startErr != nil {
			log.Printf("Warning: Firestore watcher could not start (Firebase credentials may be missing): %v", startErr)
		}
	}

	// Start the onboarding-nudge sweep on a recurring in-process ticker.
	// This replaces a Cloud Scheduler + Cloud Run Job setup: the API server
	// is a single, always-on replica (see deploy/ecommerce-deployment.yaml —
	// replicas: 1), so there's no double-fire/never-fire risk a ticker would
	// have across multiple/scaled-to-zero replicas, and it already carries
	// real DB credentials, unlike the standalone cmd/onboarding-nudges Cloud
	// Run Job (see docs/onboarding-nudges-deploy.md for that dead end).
	//
	// "Start/stop from admin-portal" is the existing Enabled toggle on the
	// Onboarding Nudges settings page — RunSweep already checks it and
	// no-ops when off, so the ticker itself never needs to start or stop;
	// only what it does each tick changes.
	nudgeCtx, cancelNudgeTicker := context.WithCancel(context.Background())
	if nudgeUC, nudgeErr := di.InitializeOnboardingNudgeUseCase(cfg); nudgeErr != nil {
		log.Printf("Warning: Could not initialize onboarding-nudge use-case for the sweep ticker: %v", nudgeErr)
		cancelNudgeTicker()
	} else {
		go runOnboardingNudgeTicker(nudgeCtx, nudgeUC)
	}

	// A shop that doesn't answer an availability-only enquiry (Food & Dining)
	// in time: the enquiry is closed and the customer is told. Off unless
	// ENQUIRY_AVAILABILITY_TIMEOUT_MIN is set above 0.
	if cfg.EnquiryAvailabilityTimeoutMin > 0 {
		go runAvailabilityTimeoutTicker(nudgeCtx, time.Duration(cfg.EnquiryAvailabilityTimeoutMin)*time.Minute)
	}

	// Restaurant table booking: unanswered manual bookings expire after 10
	// minutes, guests who never arrive become no-shows, and the next 30 days of
	// slots are generated. Every step re-checks state inside its own
	// transaction, so running twice (or on two replicas) changes nothing.
	var tableNotifier tablebooking.Notifier
	if initErr == nil {
		tableNotifier = tablePushNotifier{uc: notifUC}
		// The booking handler's own service pushes the moment a booking is made.
		tablebooking.SetDefaultNotifier(tableNotifier)
	}
	go runTableBookingTicker(nudgeCtx, tablebooking.New(dbConn), tableNotifier)
	go runWalkInPurge(nudgeCtx, walkincheckin.New(dbConn))

	// Booking requests nobody answered in time, and offered times nobody
	// answered, lapse here. ExpireRequests only acts on shops that turned
	// request expiry on and re-checks each booking's status first, so a tick is
	// a no-op for everyone else and running twice changes nothing.
	if bookingUC, bookingErr := di.InitializeBookingUseCase(cfg); bookingErr != nil {
		log.Printf("Warning: Could not initialize booking use-case for the expiry sweep ticker: %v", bookingErr)
	} else {
		go runBookingExpiryTicker(nudgeCtx, bookingUC)
	}

	// Same in-process sweep for customer onboarding nudges; a no-op every tick
	// while the Enabled toggle in admin-portal is off (its default).
	if customerNudgeUC, customerNudgeErr := di.InitializeCustomerNudgeUseCase(cfg); customerNudgeErr != nil {
		log.Printf("Warning: Could not initialize customer-nudge use-case for the sweep ticker: %v", customerNudgeErr)
	} else {
		go runCustomerNudgeTicker(nudgeCtx, customerNudgeUC)
	}

	// Rewards sweep: expires stale pending purchases and 12-month-old points,
	// and sends 7-day expiry reminders. Idempotent, so hourly is plenty.
	if rewardUC, rewardErr := di.InitializeRewardUseCase(cfg); rewardErr != nil {
		log.Printf("Warning: Could not initialize reward use-case for the sweep ticker: %v", rewardErr)
	} else {
		go runRewardSweepTicker(nudgeCtx, rewardUC)
	}
	// District growth nudge: once a day, find merchants with a stronger
	// active peer shop nearby and nudge them about it. A no-op every tick
	// while the Enabled toggle in admin-portal is off (its default).
	if districtNudgeUC, districtNudgeErr := di.InitializeDistrictNudgeUseCase(cfg); districtNudgeErr != nil {
		log.Printf("Warning: Could not initialize district-nudge use-case for the sweep ticker: %v", districtNudgeErr)
	} else {
		go runDistrictNudgeTicker(nudgeCtx, districtNudgeUC)
	}

	// Subscription expiry nudge: once a day, notify sellers whose subscription
	// is expiring within the configured window. No-ops while Enabled is false.
	if expiryNudgeUC, expiryNudgeErr := di.InitializeSubscriptionExpiryNudgeUseCase(cfg); expiryNudgeErr != nil {
		log.Printf("Warning: Could not initialize subscription-expiry-nudge use-case for the sweep ticker: %v", expiryNudgeErr)
	} else {
		go runSubscriptionExpiryNudgeTicker(nudgeCtx, expiryNudgeUC)
	}

	// Subscription expired nudge: once a day, notify sellers whose subscription
	// has ALREADY expired and who haven't renewed. No-ops while Enabled is false.
	if expiredNudgeUC, expiredNudgeErr := di.InitializeSubscriptionExpiredNudgeUseCase(cfg); expiredNudgeErr != nil {
		log.Printf("Warning: Could not initialize subscription-expired-nudge use-case for the sweep ticker: %v", expiredNudgeErr)
	} else {
		go runSubscriptionExpiredNudgeTicker(nudgeCtx, expiredNudgeUC)
	}

	// Graceful shutdown: stop watcher when OS signal is received
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	// Nightly shop-visit digest: at 23:50 IST each seller gets a push with
	// how many customers opened their shop profile that day.
	if visitDigest, visitDigestErr := di.InitializeShopVisitDigest(cfg); visitDigestErr != nil {
		log.Printf("Warning: Could not initialize shop-visit digest: %v", visitDigestErr)
	} else {
		go runShopVisitDigestScheduler(nudgeCtx, visitDigest)
	}

	go func() {
		<-quit
		log.Println("Shutdown signal received — stopping Firestore watcher")
		cancelWatcher()
		cancelNudgeTicker()
	}()

	if cfg.Security.EnableTLS {
		if cfg.Security.HTTPSRedirect {
			go func() {
				if err := runHTTPRedirectServer(cfg.Security.HTTPPort, cfg.Security.HTTPSPort); err != nil {
					log.Fatalf("failed to start HTTP redirect server: %v", err)
				}
			}()
		}
		if err := runHTTPSServer(server.Engine, cfg); err != nil {
			log.Fatal("failed to start TLS server: ", err)
		}
	} else {
		if startErr := server.Start(); startErr != nil {
			log.Fatal("failed to start server: ", startErr)
		}
	}
}

// runOnboardingNudgeTicker calls RunSweep every 15 minutes until ctx is
// cancelled. Fires once immediately on startup too, so a restart doesn't
// leave shops waiting up to 15 minutes for the first check. RunSweep itself
// is idempotent (see pkg/usecase/onboarding_nudge.go) and internally
// respects the Enabled setting, so this never needs to be told to
// start/stop — every tick is a no-op when the feature is turned off.
func runOnboardingNudgeTicker(ctx context.Context, uc usecaseinterfaces.OnboardingNudgeUseCase) {
	const interval = 15 * time.Minute
	sweep := func() {
		result, err := uc.RunSweep(ctx)
		if err != nil {
			log.Printf("WARN [onboarding-nudge ticker]: sweep failed: %v", err)
			return
		}
		if result.Disabled {
			return
		}
		if result.Sent > 0 || result.Errors > 0 {
			log.Printf("[onboarding-nudge ticker]: sent=%d skipped=%d errors=%d", result.Sent, result.Skipped, result.Errors)
		}
	}

	sweep()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("onboarding-nudge ticker: stopped")
			return
		case <-ticker.C:
			sweep()
		}
	}
}

// runAvailabilityTimeoutTicker times out unanswered availability enquiries
// every minute until ctx is cancelled. A panic or error in one tick is logged
// and the ticker carries on.
func runAvailabilityTimeoutTicker(ctx context.Context, timeout time.Duration) {
	sweep := func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("WARN [availability timeout ticker]: sweep panicked: %v", r)
			}
		}()
		fs, err := notificationSvc.SharedFirestoreClient(ctx)
		if err != nil {
			log.Printf("WARN [availability timeout ticker]: firestore client: %v", err)
			return
		}
		n, err := notificationSvc.SweepAvailabilityTimeouts(ctx, fs, timeout, time.Now())
		if err != nil {
			log.Printf("WARN [availability timeout ticker]: sweep failed: %v", err)
		}
		if n > 0 {
			log.Printf("[availability timeout ticker]: timed out %d enquiries", n)
		}
	}
	sweep()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		}
	}
}

// runBookingExpiryTicker lapses unanswered booking requests every minute until
// ctx is cancelled. A panic in one tick is logged and the ticker carries on.
func runBookingExpiryTicker(ctx context.Context, uc usecaseinterfaces.BookingUseCase) {
	sweep := func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("WARN [booking expiry ticker]: sweep panicked: %v", r)
			}
		}()
		result, err := uc.ExpireRequests(ctx)
		if err != nil {
			log.Printf("WARN [booking expiry ticker]: sweep failed: %v", err)
		} else if result.Expired > 0 || result.ProposalsLapsed > 0 || result.Errors > 0 {
			log.Printf("[booking expiry ticker]: expired=%d proposals_lapsed=%d skipped=%d errors=%d", result.Expired, result.ProposalsLapsed, result.Skipped, result.Errors)
		}
		// Arrival rules (no-show prompts, automatic no-show/completion, overrun
		// messages) run in the same tick; each is a no-op for shops that have
		// not turned arrival automation on.
		arrival, err := uc.SweepArrivals(ctx)
		if err != nil {
			log.Printf("WARN [booking arrival ticker]: sweep failed: %v", err)
			return
		}
		if arrival.Prompts+arrival.AutoNoShows+arrival.EndPrompts+arrival.AutoCompleted+arrival.OverrunNotices+arrival.Errors > 0 {
			log.Printf("[booking arrival ticker]: prompts=%d auto_no_shows=%d end_prompts=%d auto_completed=%d overrun_notices=%d errors=%d",
				arrival.Prompts, arrival.AutoNoShows, arrival.EndPrompts, arrival.AutoCompleted, arrival.OverrunNotices, arrival.Errors)
		}
	}
	sweep()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		}
	}
}

// runCustomerNudgeTicker sweeps customer onboarding nudges every 15 minutes
// until ctx is cancelled. RunSweep is idempotent and honours the Enabled flag.
func runCustomerNudgeTicker(ctx context.Context, uc usecaseinterfaces.CustomerNudgeUseCase) {
	sweep := func() {
		result, err := uc.RunSweep(ctx)
		if err != nil {
			log.Printf("WARN [customer-nudge ticker]: sweep failed: %v", err)
			return
		}
		if !result.Disabled && (result.Sent > 0 || result.Errors > 0) {
			log.Printf("[customer-nudge ticker]: sent=%d skipped=%d errors=%d", result.Sent, result.Skipped, result.Errors)
		}
	}
	sweep()
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		}
	}
}

// runRewardSweepTicker runs the rewards sweep once at startup and then hourly
// until ctx is cancelled.
func runRewardSweepTicker(ctx context.Context, uc *usecase.RewardUseCase) {
	sweep := func() {
		res, err := uc.RunSweep(ctx)
		if err != nil {
			log.Printf("WARN [reward ticker]: sweep failed: %v", err)
			return
		}
		if res.ExpiredPurchases > 0 || res.ExpiredLots > 0 || res.Reminders > 0 || res.Errors > 0 {
			log.Printf("[reward ticker]: expired_purchases=%d expired_lots=%d reminders=%d errors=%d",
				res.ExpiredPurchases, res.ExpiredLots, res.Reminders, res.Errors)
		}
	}
	sweep()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		}
	}
}

// runDistrictNudgeTicker calls RunSweep once a day until ctx is cancelled.
// Fires once immediately on startup too, same reasoning as the onboarding
// ticker. Product counts change slowly and this is a social-pressure
// message, so a daily cadence keeps it fresh without feeling spammy — unlike
// the other nudge tickers this is not a per-shop day/slot sequence, so
// there's no reason to check more often than that.
func runDistrictNudgeTicker(ctx context.Context, uc usecaseinterfaces.DistrictNudgeUseCase) {
	const interval = 24 * time.Hour
	sweep := func() {
		result, err := uc.RunSweep(ctx)
		if err != nil {
			log.Printf("WARN [district-nudge ticker]: sweep failed: %v", err)
			return
		}
		if !result.Disabled && (result.Sent > 0 || result.Errors > 0) {
			log.Printf("[district-nudge ticker]: sent=%d errors=%d", result.Sent, result.Errors)
		}
	}
	sweep()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		}
	}
}

// istToUTC converts an IST hour:minute to UTC hour:minute (IST = UTC+5:30).
func istToUTC(hourIST, minIST int) (int, int) {
	total := hourIST*60 + minIST - 5*60 - 30
	if total < 0 {
		total += 24 * 60
	}
	total %= 24 * 60
	return total / 60, total % 60
}

// durationUntilNextUTC returns how long to sleep until the next occurrence of
// hour:minute UTC. If that moment has already passed today, it returns the
// duration to tomorrow's occurrence.
func durationUntilNextUTC(hour, minute int) time.Duration {
	now := time.Now().UTC()
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, time.UTC)
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	return next.Sub(now)
}

// runSubscriptionExpiryNudgeTicker fires RunSweep once a day at the time
// configured in the admin portal (default 09:00 IST). Re-reads settings on
// each iteration so a time change takes effect without a restart.
func runSubscriptionExpiryNudgeTicker(ctx context.Context, uc usecaseinterfaces.SubscriptionExpiryNudgeUseCase) {
	for {
		settings, err := uc.GetSettings(ctx)
		hourIST, minIST := 9, 0
		if err == nil && (settings.FireHourIST != 0 || settings.FireMinuteIST != 0) {
			hourIST, minIST = settings.FireHourIST, settings.FireMinuteIST
		}
		hourUTC, minUTC := istToUTC(hourIST, minIST)
		delay := durationUntilNextUTC(hourUTC, minUTC)
		log.Printf("[subscription-expiry-nudge ticker]: next sweep in %s (%02d:%02d IST)", delay.Round(time.Minute), hourIST, minIST)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		result, runErr := uc.RunSweep(ctx)
		if runErr != nil {
			log.Printf("WARN [subscription-expiry-nudge ticker]: sweep failed: %v", runErr)
			continue
		}
		if !result.Disabled && (result.Sent > 0 || result.Errors > 0) {
			log.Printf("[subscription-expiry-nudge ticker]: sent=%d errors=%d", result.Sent, result.Errors)
		}
	}
}

// runSubscriptionExpiredNudgeTicker fires RunSweep once a day at the time
// configured in the admin portal (default 09:00 IST). Re-reads settings on
// each iteration so a time change takes effect without a restart.
func runSubscriptionExpiredNudgeTicker(ctx context.Context, uc usecaseinterfaces.SubscriptionExpiredNudgeUseCase) {
	for {
		settings, err := uc.GetSettings(ctx)
		hourIST, minIST := 9, 0
		if err == nil && (settings.FireHourIST != 0 || settings.FireMinuteIST != 0) {
			hourIST, minIST = settings.FireHourIST, settings.FireMinuteIST
		}
		hourUTC, minUTC := istToUTC(hourIST, minIST)
		delay := durationUntilNextUTC(hourUTC, minUTC)
		log.Printf("[subscription-expired-nudge ticker]: next sweep in %s (%02d:%02d IST)", delay.Round(time.Minute), hourIST, minIST)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		result, runErr := uc.RunSweep(ctx)
		if runErr != nil {
			log.Printf("WARN [subscription-expired-nudge ticker]: sweep failed: %v", runErr)
			continue
		}
		if !result.Disabled && (result.Sent > 0 || result.Errors > 0) {
			log.Printf("[subscription-expired-nudge ticker]: sent=%d errors=%d", result.Sent, result.Errors)
		}
	}
}

func runHTTPRedirectServer(httpPort, httpsPort string) error {
	redirect := func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			http.Error(w, "Use HTTPS", http.StatusBadRequest)
			return
		}

		host := r.Host
		if host == "" {
			host = "localhost"
		}
		if idx := strings.Index(host, ":"); idx != -1 {
			host = host[:idx]
		}
		if httpsPort != ":443" {
			host = fmt.Sprintf("%s%s", host, strings.TrimPrefix(httpsPort, ":"))
		}
		location := fmt.Sprintf("https://%s%s", host, r.URL.RequestURI())
		http.Redirect(w, r, location, http.StatusMovedPermanently)
	}

	return http.ListenAndServe(httpPort, http.HandlerFunc(redirect))
}

func runHTTPSServer(handler http.Handler, cfg config.Config) error {
	tlsConfig := &tls.Config{
		MinVersion:   parseTLSVersion(cfg.Security.TLSMinVersion),
		MaxVersion:   parseTLSVersion(cfg.Security.TLSMaxVersion),
		CipherSuites: parseCipherSuites(cfg.Security.CipherSuites),
	}

	server := &http.Server{
		Addr:         cfg.Security.HTTPSPort,
		Handler:      handler,
		TLSConfig:    tlsConfig,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	return server.ListenAndServeTLS(cfg.Security.TLSCertFile, cfg.Security.TLSKeyFile)
}

func parseTLSVersion(version string) uint16 {
	switch strings.TrimSpace(strings.ToLower(version)) {
	case "1.2", "tls1.2":
		return tls.VersionTLS12
	case "1.3", "tls1.3":
		return tls.VersionTLS13
	default:
		return tls.VersionTLS12
	}
}

func parseCipherSuites(names []string) []uint16 {
	if len(names) == 0 {
		return nil
	}
	var result []uint16
	for _, name := range names {
		switch strings.TrimSpace(strings.ToUpper(name)) {
		case "TLS_AES_128_GCM_SHA256":
			result = append(result, tls.TLS_AES_128_GCM_SHA256)
		case "TLS_AES_256_GCM_SHA384":
			result = append(result, tls.TLS_AES_256_GCM_SHA384)
		case "TLS_CHACHA20_POLY1305_SHA256":
			result = append(result, tls.TLS_CHACHA20_POLY1305_SHA256)
		case "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256":
			result = append(result, tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256)
		case "TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384":
			result = append(result, tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384)
		}
	}
	return result
}

// runShopVisitDigestScheduler sends the shop-visit digest every day at
// 23:50 IST. If the server starts between 23:50 and midnight it runs right
// away; RunForDay records each day so a day is never sent twice.
func runShopVisitDigestScheduler(ctx context.Context, d *usecase.ShopVisitDigest) {
	run := func() {
		res, err := d.RunForDay(ctx, time.Now())
		if err != nil {
			log.Printf("WARN [shop-visit-digest]: %v", err)
			return
		}
		if !res.AlreadySent {
			log.Printf("[shop-visit-digest] day=%s shops=%d sent=%d skipped=%d errors=%d",
				res.Day, res.Shops, res.Sent, res.Skipped, res.Errors)
		}
	}

	if usecase.ShouldRunShopVisitDigestNow(time.Now()) {
		run()
	}
	for {
		timer := time.NewTimer(time.Until(usecase.NextShopVisitDigestRun(time.Now())))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			run()
		}
	}
}

// runTableBookingTicker runs the table booking sweeps until ctx is cancelled:
// expiries and no-shows every minute, slot generation and the capacity
// reconciliation hourly. A panic in one tick is logged and the ticker carries on.
// tablePushNotifier sends table booking pushes through the existing FCM path.
type tablePushNotifier struct {
	uc usecaseinterfaces.NotificationUseCase
}

func (n tablePushNotifier) Push(ctx context.Context, ownerID, ownerType, eventType, title, body string, data map[string]string) (bool, error) {
	return n.uc.SendPushNotification(ctx, request.SendPushRequest{
		OwnerID: ownerID, OwnerType: ownerType, Title: title, Body: body,
		Data: data, EventType: eventType,
	})
}

func runTableBookingTicker(ctx context.Context, svc *tablebooking.Service, notifier tablebooking.Notifier) {
	safe := func(name string, f func()) {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("WARN [table-booking %s]: panicked: %v", name, r)
			}
		}()
		f()
	}
	safe("daily", func() { svc.RunDaily(ctx) })
	minute := time.NewTicker(time.Minute)
	hour := time.NewTicker(time.Hour)
	defer minute.Stop()
	defer hour.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-minute.C:
			safe("minute", func() { svc.RunMinute(ctx) })
			safe("notify", func() { svc.RunNotify(ctx, notifier) })
		case <-hour.C:
			safe("daily", func() { svc.RunDaily(ctx) })
		}
	}
}

// runWalkInPurge removes old walk-in check-ins, staff activity and dead staff
// links once a day. It never touches anything else, and a panic is logged.
func runWalkInPurge(ctx context.Context, svc *walkincheckin.Service) {
	run := func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("WARN [walkin-purge]: panicked: %v", r)
			}
		}()
		if n, err := svc.Purge(ctx); err != nil {
			log.Printf("WARN [walkin-purge]: %v", err)
		} else if n > 0 {
			log.Printf("[walkin-purge]: removed %d old row(s)", n)
		}
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Minute): // not during start-up
	}
	run()
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}
