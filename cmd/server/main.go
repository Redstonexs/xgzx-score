package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Redstonexs/xgzx-score/internal/config"
	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/Redstonexs/xgzx-score/internal/handler"
	"github.com/Redstonexs/xgzx-score/internal/service"
	"github.com/Redstonexs/xgzx-score/internal/store"
	"github.com/Redstonexs/xgzx-score/web"
)

func main() {
	seedFlag := flag.Bool("seed", false, "seed sample categories, participants, and judges when database is empty")
	versionFlag := flag.Bool("version", false, "print build version and exit")
	flag.Parse()

	if *versionFlag {
		fmt.Println(config.Version)
		os.Exit(0)
	}

	cfg := config.Load()

	st, err := store.Open(cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		log.Fatalf("database open failed: %v", err)
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := st.Migrate(ctx); err != nil {
		log.Fatalf("database migrate failed: %v", err)
	}
	genPassword, err := st.EnsureDefaultSiteConfig(ctx, cfg.InitialAdminPassword)
	if err != nil {
		log.Fatalf("ensure default site config failed: %v", err)
	}
	if genPassword != "" {
		log.Printf("============================================================")
		log.Printf("INITIAL ADMIN PASSWORD GENERATED (ADMIN_PASSWORD not set):")
		log.Printf("  Password: %s", genPassword)
		log.Printf("Please log in and change this password in Settings immediately.")
		log.Printf("============================================================")
	}

	if *seedFlag {
		if err := seedDemoData(ctx, st); err != nil {
			log.Fatalf("seed demo data failed: %v", err)
		}
	}

	distFS, err := web.DistFS()
	if err != nil {
		log.Fatalf("load embedded frontend failed: %v", err)
	}

	sessions := service.NewSessionManager(cfg.SessionSecret, 24*time.Hour)
	hub := service.NewScoreHub()
	srvHandler := handler.NewServer(cfg, st, sessions, hub).Router(distFS)

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srvHandler,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("xgzx-score listening on %s (driver=%s)", cfg.ListenAddr, cfg.DBDriver)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down server...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Printf("server shutdown error: %v", err)
	}
}

func seedDemoData(ctx context.Context, st *store.Store) error {
	cats, err := st.ListCategories(ctx)
	if err != nil {
		return err
	}
	if len(cats) > 0 {
		return nil
	}

	c1, err := st.CreateCategory(ctx, domain.Category{
		Name:        "才艺展示",
		SortOrder:   1,
		Description: "综合舞台表现力与艺术感染力（分数模式）",
		ScoringMode: domain.ScoringModeScore,
	})
	if err != nil {
		return err
	}
	voteSelect := 2
	c2, err := st.CreateCategory(ctx, domain.Category{
		Name:            "最佳风采投票",
		SortOrder:       2,
		Description:     "每位评委推选 2 位最具风采的选手（投票模式）",
		ScoringMode:     domain.ScoringModeVote,
		VoteSelectCount: &voteSelect,
	})
	if err != nil {
		return err
	}

	demoParticipants := []domain.Participant{
		{CategoryID: c1.ID, Name: "林星辰", SortOrder: 1, Unit: "音乐学院", Description: "钢琴独奏"},
		{CategoryID: c1.ID, Name: "苏清禾", SortOrder: 2, Unit: "舞蹈学院", Description: "古典舞"},
		{CategoryID: c1.ID, Name: "陈默", SortOrder: 3, Unit: "文学院", Description: "朗诵"},
		{CategoryID: c2.ID, Name: "周屿", SortOrder: 1, Unit: "计算机学院", Description: "风采展示 1 号"},
		{CategoryID: c2.ID, Name: "许诺", SortOrder: 2, Unit: "外国语学院", Description: "风采展示 2 号"},
		{CategoryID: c2.ID, Name: "顾安", SortOrder: 3, Unit: "美术学院", Description: "风采展示 3 号"},
	}
	for _, p := range demoParticipants {
		if _, err := st.CreateParticipant(ctx, p); err != nil {
			return err
		}
	}

	judges, err := st.BatchCreateJudges(ctx, []string{"张评委", "李评委", "王评委", "赵评委"}, 0, "")
	if err != nil {
		return err
	}
	log.Printf("seeded demo data: 2 categories, %d participants, %d judges (sample judge token: %s)", len(demoParticipants), len(judges), judges[0].Token)
	return nil
}
