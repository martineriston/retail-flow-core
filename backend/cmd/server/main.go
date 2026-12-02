package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/martineriston/retail-flow-core/backend/internal/database"
	"github.com/martineriston/retail-flow-core/backend/internal/handler"
	"github.com/martineriston/retail-flow-core/backend/internal/service"
)

func main() {
	dbPath := envOr("DB_PATH", "retail.db")
	addr := envOr("HTTP_ADDR", ":8080")

	ctx := context.Background()

	schemaPath, err := database.LocateSchema()
	if err != nil {
		log.Fatalf("skema tidak ditemukan: %v", err)
	}

	db, err := database.Open(dbPath)
	if err != nil {
		log.Fatalf("gagal membuka database: %v", err)
	}
	defer db.Close()

	if err := database.Migrate(ctx, db, schemaPath); err != nil {
		log.Fatalf("migrasi gagal: %v", err)
	}

	productService := service.NewProductService(db)
	stockService := service.NewStockService(db)
	saleService := service.NewSaleService(db)

	router := handler.NewRouter(
		handler.NewProductHandler(productService),
		handler.NewStockHandler(stockService),
		handler.NewSaleHandler(saleService),
	)

	server := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Printf("retail-flow-core backend listening on %s (db: %s, schema: %s)", addr, dbPath, schemaPath)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server berhenti: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("gagal shutdown rapi: %v", err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
