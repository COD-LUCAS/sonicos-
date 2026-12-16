package whatsapp

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/database"
	"github.com/polymorfa/hypermeow/store/sqlstore"
)

func OpenStore(ctx context.Context, driver, address string) (*sqlstore.Container, error) {
	container, _, err := OpenStoreWithDB(ctx, driver, address)
	return container, err
}

func OpenStoreWithDB(ctx context.Context, driver, address string) (*sqlstore.Container, *sql.DB, error) {
	db, err := database.Open(ctx, driver, address)
	if err != nil {
		return nil, nil, err
	}

	container := sqlstore.NewWithDB(db, driver, nil)
	if err := container.Upgrade(ctx); err != nil {
		_ = container.Close()
		_ = db.Close()
		return nil, nil, fmt.Errorf("upgrade whatsmeow store: %w", err)
	}
	if driver == "pgx" && container.LIDMap != nil {
		lidCtx, lidCancel := context.WithTimeout(ctx, 10*time.Second)
		_ = container.LIDMap.FillCache(lidCtx)
		lidCancel()
	}
	return container, db, nil
}
