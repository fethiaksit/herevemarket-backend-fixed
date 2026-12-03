package handlers

import (
	"backend/internal/config"
	"github.com/gin-gonic/gin"
)

func adminPageData(title, breadcrumb string) gin.H {
	envName := config.AppEnv.Environment
	if envName == "" {
		envName = "development"
	}
	return gin.H{
		"Title":      title,
		"Breadcrumb": breadcrumb,
		"EnvName":    envName,
		"IsStaging":  envName == "staging",
		"IsTest":     envName == "test",
	}
}

func AdminDashboardPage(c *gin.Context) {
	c.HTML(200, "dashboard.html", adminPageData("Kontrol Paneli", "Genel Bakış / Özet"))
}

func AdminLoginPage(c *gin.Context) {
	c.HTML(200, "login.html", adminPageData("Yönetici Girişi", "Oturum Aç"))
}

func AdminCategoriesPage(c *gin.Context) {
	c.HTML(200, "categories.html", adminPageData("Kategoriler", "Katalog / Kategori Yönetimi"))
}

func AdminProductsPage(c *gin.Context) {
	c.HTML(200, "products.html", adminPageData("Ürünler", "Katalog / Ürün Yönetimi"))
}

func AdminOrdersPage(c *gin.Context) {
	c.HTML(200, "orders.html", adminPageData("Siparişler", "Operasyon / Sipariş Yönetimi"))
}

func AdminImagesPage(c *gin.Context) {
	c.HTML(200, "images.html", adminPageData("Ürün Görselleri (AI)", "Katalog / Görsel Denetim ve Üretim"))
}

func AdminCouriersPage(c *gin.Context) {
	c.HTML(200, "couriers.html", adminPageData("Kuryeler", "Teslimat / Kurye Yönetimi"))
}

func AdminDeliveriesPage(c *gin.Context) {
	c.HTML(200, "deliveries.html", adminPageData("Aktif Teslimatlar", "Teslimat / Canlı Teslimat Takibi"))
}

func AdminSlidersPage(c *gin.Context) {
	c.HTML(200, "sliders.html", adminPageData("Slider & Banner", "Pazarlama / Dinamik Slider Yönetimi"))
}

func AdminCampaignsPage(c *gin.Context) {
	c.HTML(200, "campaigns.html", adminPageData("Kampanya Yönetimi", "Pazarlama / İndirim ve Kampanya Kuralları"))
}

func AdminNotificationsPage(c *gin.Context) {
	c.HTML(200, "notifications.html", adminPageData("Bildirim Merkezi", "Pazarlama / Bildirim ve İzin Yönetimi"))
}

func AdminCouponsPage(c *gin.Context) {
	c.HTML(200, "coupons.html", adminPageData("İndirim Kuponları", "Pazarlama / Kupon ve Kota Yönetimi"))
}

func AdminCustomersPage(c *gin.Context) {
	c.HTML(200, "customers.html", adminPageData("Müşteriler", "CRM / Müşteri ve Grup Yönetimi"))
}

func AdminReportsPage(c *gin.Context) {
	c.HTML(200, "reports.html", adminPageData("Satış Raporları", "Analitik / Satış, Kampanya ve Kurye Raporları"))
}
