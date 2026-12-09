package handlers

import (
	"github.com/gin-gonic/gin"
	"os"
)

func adminPageData() gin.H {
	base := ""
	if os.Getenv("ADMIN_BASE_PATH") == "/staging" {
		base = "/staging"
	}
	return gin.H{"BasePath": base}
}

func AdminLoginPage(c *gin.Context) {
	c.HTML(200, "login.html", adminPageData())
}

func AdminCategoriesPage(c *gin.Context) {
	c.HTML(200, "categories.html", adminPageData())
}

func AdminProductsPage(c *gin.Context) {
	c.HTML(200, "products.html", adminPageData())
}

func AdminOrdersPage(c *gin.Context) {
	c.HTML(200, "orders.html", adminPageData())
}
