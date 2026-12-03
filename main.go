package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/readpref"

	"backend/internal/config"
	"backend/internal/database"
	"backend/internal/handlers"
	"backend/internal/middleware"
)

func SetupRouter(db *mongo.Database, env config.Config) *gin.Engine {
	r := gin.Default()
	r.Use(func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin == "https://api.herevemarket.com" ||
			origin == "https://staging.api.herevemarket.com" ||
			origin == "https://siparisler.herevemarket.com" {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Access-Control-Allow-Headers", "Origin, Content-Type, Accept, Authorization, Idempotency-Key, X-Idempotency-Key")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		}

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	})

	if _, err := os.Stat("templates"); err == nil {
		r.LoadHTMLGlob("templates/**/*")
	}
	if _, err := os.Stat("/app/public"); err == nil {
		r.Static("/public", "/app/public")
	} else if _, err := os.Stat("public"); err == nil {
		r.Static("/public", "./public")
	}

	r.GET("/", handlers.Home())
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status": "ok",
			"env":    env.Environment,
		})
	})
	r.GET("/ready", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := db.Client().Ping(ctx, readpref.Primary()); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"status": "unavailable",
				"error":  "database unavailable",
			})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"status": "ready",
			"db":     db.Name(),
		})
	})

	r.GET("/admin", handlers.AdminDashboardPage)
	r.GET("/admin/dashboard", handlers.AdminDashboardPage)
	r.GET("/admin/login", handlers.AdminLoginPage)
	r.GET("/admin/categories", handlers.AdminCategoriesPage)
	r.GET("/admin/products", handlers.AdminProductsPage)
	r.GET("/admin/orders", handlers.AdminOrdersPage)
	r.GET("/admin/images", handlers.AdminImagesPage)

	authLimiter := middleware.NewIPRateLimiter(time.Minute, 20)
	guestOrderLimiter := middleware.NewIPRateLimiter(time.Minute, 15)

	r.POST("/auth/register", authLimiter.Middleware(), handlers.Register(db, env.JWTSecret, env.AccessTokenTTL))
	r.POST("/auth/login", authLimiter.Middleware(), handlers.Login(
		db,
		env.JWTSecret,
		env.AccessTokenTTL,
		env.RefreshTokenTTL,
	))
	r.GET("/auth/me", middleware.UserAuth(env.JWTSecret), handlers.GetMe(db))
	r.PUT("/auth/me", middleware.UserAuth(env.JWTSecret), handlers.UpdateMe(db))
	r.POST("/auth/refresh", authLimiter.Middleware(), handlers.Refresh(
		db,
		env.JWTSecret,
		env.AccessTokenTTL,
		env.RefreshTokenTTL,
	))
	r.POST("/auth/logout", handlers.Logout(db))

	r.POST("/admin/login", authLimiter.Middleware(), handlers.AdminLogin(
		db,
		env.JWTSecret,
		env.AccessTokenTTL,
		env.RefreshTokenTTL,
	))

	r.GET("/products", handlers.GetProducts(db))
	r.GET("/products/campaign", handlers.GetCampaignProducts(db))
	r.GET("/products/campaigns", handlers.GetCampaignProducts(db))
	r.GET("/products/:id", handlers.GetPublicProductByID(db))
	r.GET("/categories", handlers.GetCategories(db))
	r.GET("/delivery-zones", handlers.GetDeliveryZones())

	// Order endpoints:
	// - GET /orders is protected by UserAuth and returns only the authenticated user's own orders (never public)
	// - POST /orders creates member or guest order
	// - POST /public/orders and POST /orders/guest are rate-limited guest order endpoints
	// - POST /orders/:id/cancel cancels an order and atomically restores stock once
	r.GET("/orders", middleware.UserAuth(env.JWTSecret), handlers.GetMyOrders(db))
	r.POST("/orders", handlers.CreateOrder(db, env.JWTSecret))
	r.POST("/public/orders", guestOrderLimiter.Middleware(), handlers.CreateOrder(db, env.JWTSecret))
	r.POST("/orders/guest", guestOrderLimiter.Middleware(), handlers.CreateOrder(db, env.JWTSecret))
	r.POST("/orders/:id/cancel", middleware.UserAuth(env.JWTSecret), handlers.CancelOrderHandler(db))

	user := r.Group("/user")
	user.Use(middleware.UserAuth(env.JWTSecret))
	{
		user.GET("/orders", handlers.GetMyOrders(db))
		user.POST("/orders/:id/cancel", handlers.CancelOrderHandler(db))

		user.GET("/addresses", handlers.GetUserAddresses(db))
		user.POST("/addresses", handlers.CreateUserAddress(db))
		user.PUT("/addresses/:id", handlers.UpdateUserAddress(db))
		user.DELETE("/addresses/:id", handlers.DeleteUserAddress(db))

		user.GET("/favorites", handlers.GetUserFavorites(db))
		user.POST("/favorites", handlers.AddUserFavorite(db))
		user.DELETE("/favorites/:productId", handlers.DeleteUserFavorite(db))
	}

	admin := r.Group("/admin/api")
	admin.Use(middleware.AdminAuth(env.JWTSecret))
	{
		admin.GET("/me", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"ok": true})
		})

		admin.GET("/products", handlers.GetAllProducts(db))
		admin.GET("/products/:id", handlers.GetProductByID(db))
		admin.POST("/products", handlers.CreateProduct(db))
		admin.PUT("/products/:id", handlers.UpdateProduct(db))
		admin.DELETE("/products/:id", handlers.DeleteProduct(db))

		admin.GET("/images/audit", handlers.AdminAuditProductImages(db))
		admin.POST("/products/:id/ai-image/generate", handlers.AdminGenerateProductAIImage(db))
		admin.POST("/products/:id/ai-image/approve", handlers.AdminApproveProductAIImage(db))
		admin.POST("/products/:id/ai-image/revert", handlers.AdminRevertProductImage(db))

		admin.GET("/categories", handlers.GetAllCategories(db))
		admin.POST("/categories", handlers.CreateCategory(db))
		admin.PUT("/categories/:id", handlers.UpdateCategory(db))
		admin.DELETE("/categories/:id", handlers.DeleteCategory(db))

		admin.GET("/orders", handlers.AdminGetOrders(db))
		admin.GET("/orders/:id", handlers.AdminGetOrderByID(db))
		admin.PUT("/orders/:id/status", handlers.AdminUpdateOrderStatus(db))
		admin.POST("/orders/:id/cancel", handlers.CancelOrderHandler(db))

		admin.DELETE("/orders/:id", handlers.DeleteOrder(db))
	}

	return r
}

func main() {
	config.Load()

	client, err := database.Connect(config.AppEnv.MongoURI)
	if err != nil {
		log.Fatal(err)
	}

	db := client.Database(config.AppEnv.DBName)

	log.Printf("MongoDB connected to database=%s (env=%s)", db.Name(), config.AppEnv.Environment)

	if err := database.EnsureProductIndexes(db); err != nil {
		log.Printf("product index warning: %v", err)
	}
	if err := database.EnsureUserIndexes(db); err != nil {
		log.Printf("user index warning: %v", err)
	}
	if err := database.EnsureOrderIndexes(db); err != nil {
		log.Printf("order index warning: %v", err)
	}
	if err := database.EnsureRefreshTokenIndexes(db); err != nil {
		log.Printf("refresh token index warning: %v", err)
	}
	if err := database.EnsureIdempotencyIndexes(db); err != nil {
		log.Printf("idempotency index warning: %v", err)
	}

	r := SetupRouter(db, config.AppEnv)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	if err := r.Run(":" + port); err != nil {
		log.Fatal(err)
	}
}
