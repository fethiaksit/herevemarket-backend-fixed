package handlers

import (
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdminTemplatesKeepStagingLinksAndAssetsInsidePrefix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, base := range []string{"", "/staging"} {
		t.Run(base, func(t *testing.T) {
			t.Setenv("ADMIN_BASE_PATH", base)
			r := gin.New()
			files := []string{}
			for _, name := range []string{"login.html", "categories.html", "products.html", "orders.html"} {
				files = append(files, filepath.Join("..", "..", "templates", "admin", name))
			}
			r.LoadHTMLFiles(files...)
			r.GET("/admin/login", AdminLoginPage)
			r.GET("/admin/orders", AdminOrdersPage)
			r.GET("/admin/products", AdminProductsPage)
			r.GET("/admin/categories", AdminCategoriesPage)
			for _, path := range []string{"login", "orders", "products", "categories"} {
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest("GET", "/admin/"+path, nil))
				body := w.Body.String()
				if w.Code != 200 || !strings.Contains(body, `src="`+base+`/public/admin/admin.js"`) {
					t.Fatalf("%s base=%s: %d %s", path, base, w.Code, body)
				}
				if base != "" && (strings.Contains(body, `href="/admin/`) || strings.Contains(body, `src="/public/`)) {
					t.Fatalf("%s escapes staging prefix", path)
				}
			}
		})
	}
}
