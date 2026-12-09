package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"

	"backend/internal/config"
	"backend/internal/database"
	"backend/internal/erp"
	"backend/internal/handlers"
	"backend/internal/middleware"
)

func main() {
	config.Load()
	if flag := os.Getenv("CENTRAL_CHECKOUT_PAUSED"); flag != "" && flag != "true" && flag != "false" {
		log.Fatal("CENTRAL_CHECKOUT_PAUSED must be true or false")
	}
	if base := os.Getenv("ADMIN_BASE_PATH"); base != "" && base != "/staging" {
		log.Fatal("ADMIN_BASE_PATH must be empty or /staging")
	}
	var centralClient *erp.Client
	if flag := os.Getenv("CENTRAL_ERP_ENABLED"); flag != "" && flag != "false" && flag != "true" {
		log.Fatal("CENTRAL_ERP_ENABLED must be true or false")
	} else if flag == "true" {
		var err error
		centralClient, err = erp.NewClient(erp.Config{BaseURL: os.Getenv("ERP_BASE_URL"), Token: os.Getenv("ERP_SERVICE_TOKEN"), AllowLocalHTTP: os.Getenv("ERP_ALLOW_LOCAL_HTTP") == "true"})
		if err != nil {
			log.Fatal(err)
		}
	}

	client, err := database.Connect(config.AppEnv.MongoURI)
	if err != nil {
		log.Fatal(err)
	}

	db := client.Database(config.AppEnv.DBName)

	log.Println("MongoDB connected to:", db.Name())

	if err := database.EnsureProductIndexes(db); err != nil {
		log.Printf("⚠️ product index warning: %v", err)
	}
	if err := database.EnsureUserIndexes(db); err != nil {
		log.Printf("⚠️ user index warning: %v", err)
	}
	if err := database.EnsureOrderIndexes(db); err != nil {
		log.Printf("⚠️ order index warning: %v", err)
	}

	var centralOrders *handlers.CentralOrderHandler
	if centralClient != nil {
		if err := database.EnsureCentralOrderIndexes(db); err != nil {
			log.Fatal("central order indexes could not be verified")
		}
		centralOrders = handlers.NewCentralOrderHandler(centralClient, db)
		go centralOrders.RunOutbox(context.Background())
	}
	r := gin.Default()
	_ = r.SetTrustedProxies([]string{"127.0.0.1", "::1"})
	authLimit := middleware.RateLimit(10, time.Minute)
	orderLimit := middleware.RateLimit(30, time.Minute)
	checkoutGate := middleware.CheckoutGate(os.Getenv("CENTRAL_CHECKOUT_PAUSED") == "true")
	mobileVersionGate := middleware.MobileVersionGate(os.Getenv("MIN_MOBILE_VERSION"))
	catalogLimit := middleware.RateLimit(300, time.Minute)
	r.Use(func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin == "https://api.herevemarket.com" || origin == "https://siparisler.herevemarket.com" || origin == "https://herevemarket.com" || origin == "https://www.herevemarket.com" {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Access-Control-Allow-Headers", "Origin, Content-Type, Accept, Authorization, Idempotency-Key, X-Order-Source, X-Client-Platform, X-App-Version, X-Client-Capabilities")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		}

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	})
	r.LoadHTMLGlob("templates/**/*")
	r.Static("/public", handlers.PublicDirectory())

	r.GET("/", handlers.Home())
	r.GET("/client-policy", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"minMobileVersion":  os.Getenv("MIN_MOBILE_VERSION"),
			"centralErpEnabled": centralClient != nil,
			"checkoutPaused":    os.Getenv("CENTRAL_CHECKOUT_PAUSED") == "true",
		})
	})
	r.GET("/admin/login", handlers.AdminLoginPage)
	r.GET("/admin/categories", handlers.AdminCategoriesPage)
	r.GET("/admin/products", handlers.AdminProductsPage)
	r.GET("/admin/orders", handlers.AdminOrdersPage)

	r.POST("/auth/register", authLimit, handlers.Register(db, config.AppEnv.JWTSecret, config.AppEnv.AccessTokenTTL))
	r.POST("/auth/login", authLimit, handlers.Login(
		db,
		config.AppEnv.JWTSecret,
		config.AppEnv.AccessTokenTTL,
		config.AppEnv.RefreshTokenTTL,
	))
	r.GET("/auth/me", middleware.UserAuth(config.AppEnv.JWTSecret), handlers.GetMe(db))
	r.PUT("/auth/me", middleware.UserAuth(config.AppEnv.JWTSecret), handlers.UpdateMe(db))
	r.POST("/auth/refresh", handlers.Refresh(
		db,
		config.AppEnv.JWTSecret,
		config.AppEnv.AccessTokenTTL,
		config.AppEnv.RefreshTokenTTL,
	))
	r.POST("/auth/logout", handlers.Logout(db))

	r.POST("/admin/login", authLimit, handlers.AdminLogin(
		db,
		config.AppEnv.JWTSecret,
		config.AppEnv.AccessTokenTTL,
		config.AppEnv.RefreshTokenTTL,
	))

	if centralClient != nil {
		catalog := handlers.NewCentralCatalogHandler(centralClient, db)
		r.GET("/products", catalogLimit, catalog.List)
		r.GET("/products/campaign", catalogLimit, catalog.Campaigns)
		r.GET("/products/campaigns", catalogLimit, catalog.Campaigns)
		r.GET("/products/:id", catalogLimit, catalog.Get)
		r.GET("/categories", catalogLimit, catalog.Categories)
		r.POST("/orders", orderLimit, checkoutGate, mobileVersionGate, centralOrders.Create(config.AppEnv.JWTSecret))
		r.POST("/public/orders", orderLimit, checkoutGate, mobileVersionGate, centralOrders.Create(config.AppEnv.JWTSecret))
	} else {
		r.GET("/products", handlers.GetProducts(db))
		r.GET("/categories", handlers.GetCategories(db))
		r.GET("/products/campaign", handlers.GetCampaignProducts(db))
		r.GET("/products/campaigns", handlers.GetCampaignProducts(db))
		r.GET("/products/:id", handlers.GetPublicProduct(db))
		r.POST("/orders", orderLimit, checkoutGate, handlers.CreateOrder(db, config.AppEnv.JWTSecret))
	}

	user := r.Group("/user")
	user.Use(middleware.UserAuth(config.AppEnv.JWTSecret))
	{
		user.GET("/orders", handlers.GetMyOrders(db))

		user.GET("/addresses", handlers.GetUserAddresses(db))
		user.POST("/addresses", handlers.CreateUserAddress(db))
		user.PUT("/addresses/:id", handlers.UpdateUserAddress(db))
		user.DELETE("/addresses/:id", handlers.DeleteUserAddress(db))

		if centralClient != nil {
			catalog := handlers.NewCentralCatalogHandler(centralClient, db)
			user.GET("/favorites", catalog.Favorites)
			user.POST("/favorites", catalog.AddFavorite)
			user.DELETE("/favorites/:productId", catalog.DeleteFavorite)
		} else {
			user.GET("/favorites", handlers.GetUserFavorites(db))
			user.POST("/favorites", handlers.AddUserFavorite(db))
			user.DELETE("/favorites/:productId", handlers.DeleteUserFavorite(db))
		}
	}

	admin := r.Group("/admin/api")
	admin.Use(middleware.AdminAuth(config.AppEnv.JWTSecret))
	if centralClient != nil {
		admin.Use(handlers.CentralCatalogOwnership())
	}
	{
		admin.GET("/me", func(c *gin.Context) {
			c.JSON(200, gin.H{"ok": true})
		})

		if centralClient != nil {
			catalog := handlers.NewCentralCatalogHandler(centralClient, db)
			admin.GET("/products", catalog.List)
			admin.GET("/products/:id", catalog.Get)
			admin.GET("/categories", catalog.Categories)
		} else {
			admin.GET("/products", handlers.GetAllProducts(db))
			admin.GET("/products/:id", handlers.GetProductByID(db))
			admin.GET("/categories", handlers.GetAllCategories(db))
		}
		admin.POST("/products", handlers.CreateProduct(db))
		admin.PUT("/products/:id", handlers.UpdateProduct(db))
		admin.DELETE("/products/:id", handlers.DeleteProduct(db))

		admin.POST("/categories", handlers.CreateCategory(db))
		admin.PUT("/categories/:id", handlers.UpdateCategory(db))
		admin.DELETE("/categories/:id", handlers.DeleteCategory(db))

		admin.GET("/orders", handlers.AdminGetOrders(db))
		admin.GET("/orders/:id", handlers.AdminGetOrderByID(db))
		if centralOrders != nil {
			admin.PUT("/orders/:id/status", centralOrders.AdminStatus)
			admin.POST("/orders/:id/collect", centralOrders.AdminCollect)
			admin.DELETE("/orders/:id", centralOrders.AdminDelete)
		} else {
			admin.PUT("/orders/:id/status", handlers.AdminUpdateOrderStatus(db))
			admin.DELETE("/orders/:id", handlers.DeleteOrder(db))
		}
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	if err := r.Run(net.JoinHostPort(os.Getenv("LISTEN_HOST"), port)); err != nil {
		log.Fatal("HTTP server stopped")
	}
}
