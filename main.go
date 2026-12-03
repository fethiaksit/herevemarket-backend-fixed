package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"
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

	// FAZ 03.0 Security: Restrict trusted proxies so X-Forwarded-For cannot spoof IP rate limits
	trustedProxies := []string{"127.0.0.1", "::1"}
	if rawProxies := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES")); rawProxies != "" {
		trustedProxies = nil
		for _, p := range strings.Split(rawProxies, ",") {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				trustedProxies = append(trustedProxies, trimmed)
			}
		}
	}
	if err := r.SetTrustedProxies(trustedProxies); err != nil {
		log.Printf("trusted proxies config warning: %v", err)
	}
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
	r.GET("/admin/couriers", handlers.AdminCouriersPage)
	r.GET("/admin/deliveries", handlers.AdminDeliveriesPage)
	r.GET("/admin/sliders", handlers.AdminSlidersPage)
	r.GET("/admin/campaigns", handlers.AdminCampaignsPage)
	r.GET("/admin/notifications", handlers.AdminNotificationsPage)
	r.GET("/admin/coupons", handlers.AdminCouponsPage)
	r.GET("/admin/customers", handlers.AdminCustomersPage)
	r.GET("/admin/reports", handlers.AdminReportsPage)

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
	r.GET("/sliders", handlers.GetPublicSliders(db))
	r.GET("/campaigns", handlers.GetPublicCampaigns(db))
	r.POST("/pricing/preview", handlers.PreviewCartPricing(db, env.JWTSecret))
	r.POST("/coupons/validate", handlers.ValidatePublicCoupon(db, env.JWTSecret))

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
	r.GET("/orders/:id/tracking", handlers.GetOrderTracking(db, env.JWTSecret))

	user := r.Group("/user")
	user.Use(middleware.UserAuth(env.JWTSecret))
	{
		user.GET("/orders", handlers.GetMyOrders(db))
		user.GET("/orders/:id/tracking", handlers.GetOrderTracking(db, env.JWTSecret))
		user.POST("/orders/:id/cancel", handlers.CancelOrderHandler(db))

		user.GET("/addresses", handlers.GetUserAddresses(db))
		user.POST("/addresses", handlers.CreateUserAddress(db))
		user.PUT("/addresses/:id", handlers.UpdateUserAddress(db))
		user.DELETE("/addresses/:id", handlers.DeleteUserAddress(db))

		user.GET("/favorites", handlers.GetUserFavorites(db))
		user.POST("/favorites", handlers.AddUserFavorite(db))
		user.DELETE("/favorites/:productId", handlers.DeleteUserFavorite(db))

		user.GET("/notification-preferences", handlers.GetUserNotificationPreferences(db))
		user.PUT("/notification-preferences", handlers.UpdateUserNotificationPreferences(db))
		user.POST("/push-token", handlers.RegisterCustomerPushToken(db))
		user.DELETE("/push-token", handlers.RemoveCustomerPushToken(db))
		user.GET("/notifications", handlers.GetCustomerInboxNotifications(db))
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
		admin.GET("/orders/:id/status-history", handlers.AdminGetOrderStatusHistory(db))
		admin.PUT("/orders/:id/status", handlers.AdminUpdateOrderStatus(db))
		admin.POST("/orders/:id/cancel", handlers.CancelOrderHandler(db))
		admin.POST("/orders/:id/assign-courier", handlers.AdminAssignCourier(db))
		admin.POST("/orders/:id/reassign-courier", handlers.AdminReassignCourier(db))
		admin.POST("/orders/:id/delivery-code/override", handlers.AdminOverrideDeliveryCode(db))
		admin.POST("/orders/:id/return-restock", handlers.AdminReturnFailedOrderRestock(db))
		admin.DELETE("/orders/:id", handlers.DeleteOrder(db))

		admin.GET("/couriers", handlers.AdminListCouriers(db))
		admin.POST("/couriers", handlers.AdminCreateCourier(db))
		admin.GET("/couriers/:id", handlers.AdminGetCourierByID(db))
		admin.PUT("/couriers/:id", handlers.AdminUpdateCourier(db))
		admin.PATCH("/couriers/:id/status", handlers.AdminUpdateCourierStatus(db))
		admin.GET("/couriers/:id/orders", handlers.AdminGetCourierOrders(db))
		admin.GET("/deliveries", handlers.AdminListActiveDeliveries(db))

		admin.GET("/sliders", handlers.AdminListSliders(db))
		admin.POST("/sliders", handlers.AdminCreateSlider(db))
		admin.PUT("/sliders/:id", handlers.AdminUpdateSlider(db))
		admin.PATCH("/sliders/:id/status", handlers.AdminToggleSliderStatus(db))
		admin.PATCH("/sliders/reorder", handlers.AdminReorderSliders(db))
		admin.DELETE("/sliders/:id", handlers.AdminDeleteSlider(db))

		admin.GET("/campaigns", handlers.AdminListCampaigns(db))
		admin.POST("/campaigns", handlers.AdminCreateCampaign(db))
		admin.PUT("/campaigns/:id", handlers.AdminUpdateCampaign(db))
		admin.PATCH("/campaigns/:id/status", handlers.AdminToggleCampaignStatus(db))
		admin.DELETE("/campaigns/:id", handlers.AdminDeleteCampaign(db))

		admin.GET("/notifications/push-status", handlers.AdminGetPushConfigStatus())
		admin.GET("/notifications", handlers.AdminListNotifications(db))
		admin.POST("/notifications", handlers.AdminCreateNotification(db))
		admin.DELETE("/notifications/:id", handlers.AdminDeleteNotification(db))

		admin.GET("/coupons", handlers.AdminListCoupons(db))
		admin.POST("/coupons", handlers.AdminCreateCoupon(db))
		admin.PUT("/coupons/:id", handlers.AdminUpdateCoupon(db))
		admin.PATCH("/coupons/:id/status", handlers.AdminToggleCouponStatus(db))
		admin.DELETE("/coupons/:id", handlers.AdminDeleteCoupon(db))

		admin.GET("/customers/segment-rules", handlers.AdminGetSegmentRules(db))
		admin.PUT("/customers/segment-rules", handlers.AdminUpdateSegmentRules(db))
		admin.GET("/customers", handlers.AdminListCustomers(db))
		admin.GET("/customers/:id", handlers.AdminGetCustomerByID(db))
		admin.PATCH("/customers/:id/status", handlers.AdminUpdateCustomerStatus(db))

		admin.GET("/reports/sales", handlers.AdminGetSalesReport(db))
		admin.GET("/reports/sales/export.csv", handlers.AdminExportSalesCSV(db))
	}

	// Courier Auth & Protected Delivery API Group (FAZ 03.2 / 03.3)
	courierLocationLimiter := middleware.NewIPRateLimiter(time.Minute, 120)
	courierCodeLimiter := middleware.NewIPRateLimiter(time.Minute, 15)

	r.POST("/courier/auth/login", authLimiter.Middleware(), handlers.CourierLogin(db, env.JWTSecret, env.AccessTokenTTL, env.RefreshTokenTTL))
	r.POST("/courier/auth/refresh", authLimiter.Middleware(), handlers.CourierRefresh(db, env.JWTSecret, env.AccessTokenTTL, env.RefreshTokenTTL))
	r.POST("/courier/auth/logout", handlers.CourierLogout(db))

	courier := r.Group("/courier")
	courier.Use(middleware.CourierAuth(db, env.JWTSecret))
	{
		courier.GET("/me", handlers.CourierGetMe(db))
		courier.PATCH("/availability", handlers.CourierUpdateAvailability(db))
		courier.GET("/dashboard", handlers.CourierDashboard(db))
		courier.GET("/orders", handlers.CourierGetOrders(db))
		courier.GET("/orders/:id", handlers.CourierGetOrderByID(db))
		courier.POST("/orders/:id/accept", handlers.CourierAcceptOrder(db))
		courier.POST("/orders/:id/start", handlers.CourierStartDelivery(db))
		courier.POST("/orders/:id/complete", courierCodeLimiter.Middleware(), handlers.CourierCompleteOrder(db))
		courier.POST("/orders/:id/fail", handlers.CourierFailDelivery(db))
		courier.POST("/location", courierLocationLimiter.Middleware(), handlers.CourierUpdateLocation(db))
		courier.POST("/push-token", handlers.CourierRegisterPushToken(db))
		courier.DELETE("/push-token", handlers.CourierRemovePushToken(db))
		courier.GET("/history", handlers.CourierGetHistory(db))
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
	if err := database.EnsureCourierIndexes(db); err != nil {
		log.Printf("courier index warning: %v", err)
	}
	if err := database.EnsureMarketingIndexes(db); err != nil {
		log.Printf("marketing index warning: %v", err)
	}
	if err := handlers.SeedDefaultSlidersIfEmpty(db); err != nil {
		log.Printf("default slider seed warning: %v", err)
	}
	handlers.StartScheduledNotificationWorker(db)

	r := SetupRouter(db, config.AppEnv)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	if err := r.Run(":" + port); err != nil {
		log.Fatal(err)
	}
}
