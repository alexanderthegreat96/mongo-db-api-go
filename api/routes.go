package api

import (
	"fmt"

	"github.com/alexanderthegreat96/mongo-db-api-go/apikeys"
	"github.com/alexanderthegreat96/mongo-db-api-go/config"
	"github.com/alexanderthegreat96/mongo-db-api-go/driver"
	"github.com/gin-gonic/gin"
)

// NewRouter builds the engine with its middleware and routes.
func NewRouter(mongoDb *driver.MongoDBHandler, cfg *config.Config, store *apikeys.Store) (*gin.Engine, error) {
	gin.SetMode(gin.ReleaseMode)

	router := gin.Default()
	// forwarding headers are only believed from known proxies, otherwise clients
	// could choose their own address and evade the rate limit
	if err := router.SetTrustedProxies(cfg.TrustedProxies()); err != nil {
		return nil, fmt.Errorf("TRUSTED_PROXIES: %w", err)
	}
	router.Use(accessMiddleware(!cfg.IsDev(), cfg.APIKey(), store, newRateLimiter(cfg.RateLimitPerMinute(), cfg.RateLimitBurst())))
	registerRoutes(router, NewHandler(mongoDb))
	return router, nil
}

func registerRoutes(router *gin.Engine, h *Handler) {
	router.GET("/db/databases", h.ListDatabases)
	router.DELETE("/db/:db_name/delete", h.DeleteDatabase)
	router.GET("/db/:db_name/tables", h.ListTables)
	router.DELETE("/db/:db_name/:table_name/delete", h.DeleteTable)
	router.GET("/db/:db_name/:table_name/select", h.Select)
	router.GET("/db/:db_name/:table_name/get/:mongo_id", h.GetByID)
	router.POST("/db/:db_name/:table_name/insert", h.Insert)
	router.PUT("/db/:db_name/:table_name/update/:mongo_id", h.UpdateByID)
	router.PUT("/db/:db_name/:table_name/update-where", h.UpdateWhere)
	router.DELETE("/db/:db_name/:table_name/delete/:mongo_id", h.DeleteByID)
	router.DELETE("/db/:db_name/:table_name/delete-where", h.DeleteWhere)
	router.POST("/db/:db_name/:table_name/custom-query", h.CustomQuery)
	router.GET("/db/:db_name/:table_name/count", h.Count)
}
