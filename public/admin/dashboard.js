requireAuth();

(function () {
  "use strict";

  const STATUS_MAP = {
    pending: { label: "Beklemede", cls: "hm-badge-warning" },
    approved: { label: "Onaylandı", cls: "hm-badge-success" },
    delivered: { label: "Teslim Edildi", cls: "hm-badge-success" },
    cancelled: { label: "İptal Edildi", cls: "hm-badge-error" },
  };

  function el(id) {
    return document.getElementById(id);
  }

  function formatLocationSummary(order) {
    const addr = order && order.address;
    if (!addr || typeof addr !== "object") {
      return '<span class="muted">Adres belirtilmedi</span>';
    }
    const parts = [addr.neighborhood, addr.district, addr.city].filter(Boolean);
    const hasCoords =
      typeof addr.latitude === "number" &&
      typeof addr.longitude === "number" &&
      (addr.latitude !== 0 || addr.longitude !== 0);
    const label = parts.length > 0 ? parts.join(", ") : addr.title || addr.fullText || "-";
    const gpsBadge = hasCoords
      ? ' <span class="hm-badge hm-badge-info" style="font-size:10px;padding:2px 6px;">GPS</span>'
      : "";
    return `${HM_ADMIN.escapeHtml(label)}${gpsBadge}`;
  }

  function renderRecentOrders(orders) {
    const tbody = el("dashRecentOrdersBody");
    if (!tbody) return;
    if (!Array.isArray(orders) || orders.length === 0) {
      tbody.innerHTML = '<tr><td colspan="4" class="muted">Henüz sipariş kaydı bulunmuyor.</td></tr>';
      return;
    }

    tbody.innerHTML = orders
      .slice(0, 6)
      .map((order) => {
        const st = STATUS_MAP[(order.status || "").toLowerCase()] || {
          label: order.status || "-",
          cls: "hm-badge-neutral",
        };
        const code = HM_ADMIN.escapeHtml(order.orderCode || "-");
        const phone = HM_ADMIN.escapeHtml(order.userPhone || "-");
        return `
          <tr>
            <td>
              <strong>${code}</strong><br>
              <span class="muted">${phone}</span>
            </td>
            <td>${formatLocationSummary(order)}</td>
            <td><strong>${HM_ADMIN.formatTRY(order.totalPrice || 0)}</strong></td>
            <td><span class="hm-badge ${st.cls}">${st.label}</span></td>
          </tr>
        `;
      })
      .join("");
  }

  function renderLowStock(products) {
    const container = el("dashLowStockList");
    if (!container) return;
    if (!Array.isArray(products) || products.length === 0) {
      container.innerHTML = '<div class="muted">Henüz ürün bulunmuyor.</div>';
      return;
    }

    const sorted = [...products].sort((a, b) => (Number(a.stock) || 0) - (Number(b.stock) || 0));
    const display = sorted.slice(0, 6);

    container.innerHTML = display
      .map((p) => {
        const stock = Number(p.stock) || 0;
        const badgeCls =
          stock <= 0 ? "hm-badge-error" : stock <= 5 ? "hm-badge-warning" : "hm-badge-success";
        const badgeText = stock <= 0 ? "Tükendi" : `${stock} adet`;
        const imgSrc = p.imagePath
          ? HM_ADMIN.resolvePublicAssetUrl(p.imagePath)
          : HM_ADMIN.resolveAppUrl("/public/admin/assets/logo.png");
        const priceHtml =
          p.saleEnabled && Number(p.salePrice) > 0
            ? `<strong>${HM_ADMIN.formatTRY(p.salePrice)}</strong> <span class="muted" style="text-decoration:line-through;">${HM_ADMIN.formatTRY(p.price)}</span>`
            : `<strong>${HM_ADMIN.formatTRY(p.price)}</strong>`;

        return `
          <div class="hm-low-stock-item">
            <div class="hm-product-cell">
              <img class="hm-product-thumb" src="${imgSrc}" alt="${HM_ADMIN.escapeHtml(p.name || "Ürün")}" loading="lazy" />
              <div>
                <div class="hm-product-title">${HM_ADMIN.escapeHtml(p.name || "-")}</div>
                <div class="hm-product-sub">${HM_ADMIN.escapeHtml(p.brand || "Markasız")} • ${priceHtml}</div>
              </div>
            </div>
            <span class="hm-badge ${badgeCls}">${badgeText}</span>
          </div>
        `;
      })
      .join("");
  }

  async function loadDashboard() {
    setText("dashUpdatedAt", "Veriler güncelleniyor...");

    try {
      const [prodRes, catRes, orderRes, imgRes] = await Promise.all([
        fetch("/admin/api/products?page=1&limit=100", { headers: authHeaders() }),
        fetch("/admin/api/categories", { headers: authHeaders() }),
        fetch("/admin/api/orders?page=1&limit=50", { headers: authHeaders() }),
        fetch("/admin/api/images/audit?status=all", { headers: authHeaders() }),
      ]);

      if (
        handleUnauthorized(prodRes) ||
        handleUnauthorized(catRes) ||
        handleUnauthorized(orderRes) ||
        handleUnauthorized(imgRes)
      ) {
        return;
      }

      const [prodPayload, catPayload, orderPayload, imgPayload] = await Promise.all([
        safeJson(prodRes),
        safeJson(catRes),
        safeJson(orderRes),
        safeJson(imgRes),
      ]);

      const products = Array.isArray(prodPayload?.data)
        ? prodPayload.data
        : Array.isArray(prodPayload)
        ? prodPayload
        : [];
      const totalProducts = Number(prodPayload?.pagination?.total ?? products.length);
      const activeProducts = products.filter((p) => p.isActive !== false).length;
      const campaignProducts = products.filter((p) => p.isCampaign === true).length;
      const lowStockProducts = products.filter((p) => (Number(p.stock) || 0) <= 5);
      const outOfStockCount = products.filter((p) => (Number(p.stock) || 0) <= 0).length;

      const categories = Array.isArray(catPayload?.data)
        ? catPayload.data
        : Array.isArray(catPayload)
        ? catPayload
        : [];
      const activeCategories = categories.filter((c) => c.isActive !== false).length;

      const orders = Array.isArray(orderPayload?.data) ? orderPayload.data : [];
      const totalOrders = Number(orderPayload?.pagination?.total ?? orders.length);
      const pendingOrders = orders.filter((o) => (o.status || "").toLowerCase() === "pending").length;
      const revenue = orders
        .filter((o) => (o.status || "").toLowerCase() !== "cancelled")
        .reduce((sum, o) => sum + (Number(o.totalPrice) || 0), 0);

      const imgSummary = imgPayload?.summary || {};
      const missingOrBroken =
        Number(imgSummary.missingImages || 0) + Number(imgSummary.brokenImages || 0);

      setText("kpiTotalProducts", String(totalProducts));
      setText("kpiProductsMeta", `${activeProducts} aktif • ${campaignProducts} kampanyalı`);

      setText("kpiTotalCategories", String(categories.length));
      setText("kpiCategoriesMeta", `${activeCategories} aktif kategori`);

      setText("kpiTotalOrders", String(totalOrders));
      setText("kpiOrdersMeta", `${pendingOrders} beklemede`);

      setText("kpiRevenue", HM_ADMIN.formatTRY(revenue));
      setText("kpiRevenueMeta", `${orders.length} son sipariş üzerinden`);

      setText("kpiLowStock", String(lowStockProducts.length));
      setText("kpiLowStockMeta", `${outOfStockCount} tükenen ürün`);

      setText("kpiImageIssues", String(missingOrBroken));
      setText(
        "kpiImageMeta",
        `${Number(imgSummary.missingImages || 0)} eksik • ${Number(imgSummary.brokenImages || 0)} bozuk`
      );

      renderRecentOrders(orders);
      renderLowStock(products);

      setText("dashUpdatedAt", "Son güncelleme: " + new Date().toLocaleTimeString("tr-TR"));
    } catch (err) {
      console.error("[Dashboard] load failed", err);
      setText("dashUpdatedAt", "Veriler alınamadı");
      showToast("Kontrol paneli verileri yüklenirken bir hata oluştu.", "error");
    }
  }

  document.addEventListener("DOMContentLoaded", function () {
    el("dashRefreshBtn")?.addEventListener("click", loadDashboard);
    loadDashboard();
  });
})();
