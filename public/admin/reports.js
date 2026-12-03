requireAuth();

(function () {
  "use strict";

  function el(id) {
    return document.getElementById(id);
  }

  function formatMoney(v) {
    return `${Number(v || 0).toLocaleString("tr-TR", { minimumFractionDigits: 2, maximumFractionDigits: 2 })} TL`;
  }

  function buildQuery() {
    const from = el("repFrom").value;
    const to = el("repTo").value;
    const gran = el("repGranularity").value;
    const params = new URLSearchParams();
    if (from) params.set("from", from);
    if (to) params.set("to", to);
    if (gran) params.set("granularity", gran);
    return params.toString();
  }

  function renderChart(series) {
    const box = el("seriesChartContainer");
    if (!series.length) {
      box.innerHTML = '<div class="muted" style="padding:20px;">Seçilen tarih aralığında sipariş kaydı bulunmuyor.</div>';
      return;
    }
    const maxVal = Math.max(...series.map((s) => Number(s.completedOrderAmount || 0)), 1);
    const esc = HM_ADMIN.escapeHtml;
    box.innerHTML = series
      .map((s) => {
        const amt = Number(s.completedOrderAmount || 0);
        const h = Math.max(6, Math.round((amt / maxVal) * 140));
        return `
          <div class="report-bar-col" title="${esc(s.periodLabel)}: ${formatMoney(amt)} (${s.completedOrders} teslim / ${s.totalOrders} toplam)">
            <div style="font-size:11px;font-weight:600;">${amt > 0 ? Math.round(amt) + "₺" : "0₺"}</div>
            <div class="report-bar-fill" style="height:${h}px;"></div>
            <div class="report-bar-label">${esc(s.periodLabel)}</div>
          </div>
        `;
      })
      .join("");
  }

  async function loadReport() {
    try {
      const q = buildQuery();
      const res = await apiFetch(`/admin/api/reports/sales?${q}`);
      const sum = res?.summary || {};
      const esc = HM_ADMIN.escapeHtml;

      el("accountingDisclaimer").textContent = "Not: " + (res?.accountingNote || "");
      el("profitabilityDisclaimer").textContent = "Kârlılık: " + (res?.profitabilityNote || "");

      el("kpiRepCompletedAmt").textContent = formatMoney(sum.completedOrderAmount);
      el("kpiRepCompletedCnt").textContent = `${sum.completedOrders || 0} teslim edilen sipariş`;
      el("kpiRepOpenAmt").textContent = formatMoney(sum.openOrderAmount);
      el("kpiRepOpenCnt").textContent = `${sum.openOrders || 0} açık sipariş`;
      el("kpiRepAvgBasket").textContent = formatMoney(sum.averageBasketAmount);
      el("kpiRepCancelledCnt").textContent = `${sum.cancelledOrders || 0} iptal`;
      el("kpiRepCancelledAmt").textContent = `İptal tutarı: ${formatMoney(sum.cancelledOrderAmount)} (ciro dışı)`;
      el("kpiRepCampDisc").textContent = formatMoney(sum.totalCampaignDiscount);
      el("kpiRepCouponDisc").textContent = formatMoney(sum.totalCouponDiscount);

      renderChart(Array.isArray(res?.series) ? res.series : []);

      const prods = Array.isArray(res?.topProducts) ? res.topProducts : [];
      el("topProductsBody").innerHTML = prods.length
        ? prods
            .map(
              (p) =>
                `<tr><td><strong>${esc(p.name)}</strong></td><td>${p.quantity}</td><td>${p.orderCount}</td><td>${formatMoney(p.salesAmount)}</td></tr>`
            )
            .join("")
        : '<tr><td colspan="4" class="muted">Veri yok</td></tr>';

      const cats = Array.isArray(res?.categorySales) ? res.categorySales : [];
      el("categorySalesBody").innerHTML = cats.length
        ? cats
            .map((c) => `<tr><td><strong>${esc(c.category)}</strong></td><td>${c.quantity}</td><td>${formatMoney(c.salesAmount)}</td></tr>`)
            .join("")
        : '<tr><td colspan="3" class="muted">Veri yok</td></tr>';

      const camps = Array.isArray(res?.campaignPerformance) ? res.campaignPerformance : [];
      const cups = Array.isArray(res?.couponPerformance) ? res.couponPerformance : [];
      const promoRows = [
        ...camps.map(
          (c) =>
            `<tr><td><strong>${esc(c.name)}</strong></td><td>Kampanya (${esc(c.type)})</td><td>${c.ordersApplied}</td><td>${formatMoney(c.totalDiscountAmount)}</td></tr>`
        ),
        ...cups.map(
          (cp) =>
            `<tr><td><code>${esc(cp.code)}</code></td><td>Kupon</td><td>${cp.ordersRedeemed} (${cp.ordersCancelled} iptal)</td><td>${formatMoney(cp.totalDiscountAmount)}</td></tr>`
        ),
      ];
      el("promoPerfBody").innerHTML = promoRows.length
        ? promoRows.join("")
        : '<tr><td colspan="4" class="muted">Henüz kampanya veya kupon kullanımı yok</td></tr>';

      const couriers = Array.isArray(res?.courierPerformance) ? res.courierPerformance : [];
      el("courierPerfBody").innerHTML = couriers.length
        ? couriers
            .map(
              (cr) =>
                `<tr><td><strong>${esc(cr.courierName)}</strong></td><td>${cr.deliveredCount}</td><td>${cr.failedCount}</td><td>${cr.avgDeliveryMinutes > 0 ? cr.avgDeliveryMinutes + " dk" : "-"}</td></tr>`
            )
            .join("")
        : '<tr><td colspan="4" class="muted">Kurye teslimat kaydı yok</td></tr>';
    } catch (err) {
      alert("Rapor yüklenemedi: " + err.message);
    }
  }

  // Initialize default 30-day window
  const now = new Date();
  const past = new Date(now.getTime() - 30 * 24 * 3600 * 1000);
  el("repTo").value = now.toISOString().slice(0, 10);
  el("repFrom").value = past.toISOString().slice(0, 10);

  el("applyReportFilterBtn").addEventListener("click", loadReport);
  el("repGranularity").addEventListener("change", loadReport);

  el("exportCsvBtn").addEventListener("click", async () => {
    try {
      const q = buildQuery();
      const token = (typeof window.getToken === "function" && window.getToken()) || "";
      const resp = await fetch(`/admin/api/reports/sales/export.csv?${q}`, {
        credentials: "include",
        headers: token ? { Authorization: `Bearer ${token}` } : {},
      });
      if (!resp.ok) throw new Error("CSV indirilemedi");
      const blob = await resp.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `herevemarket-satis-raporu-${new Date().toISOString().slice(0, 10)}.csv`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } catch (err) {
      alert("CSV dışa aktarma hatası: " + err.message);
    }
  });

  loadReport();
})();
