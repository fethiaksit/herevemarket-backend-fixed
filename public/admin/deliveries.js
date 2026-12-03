requireAuth();

(function () {
  "use strict";

  let timer = null;

  function el(id) {
    return document.getElementById(id);
  }

  function fmtTime(v) {
    if (!v) return "-";
    const d = new Date(v);
    return Number.isNaN(d.getTime()) ? "-" : d.toLocaleTimeString("tr-TR", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  }

  function statusBadgeClass(st) {
    const s = (st || "").toLowerCase();
    if (s === "delivered") return "hm-badge-success";
    if (s === "delivery_failed" || s === "cancelled") return "hm-badge-error";
    if (s === "out_for_delivery" || s === "shipped" || s === "assigned") return "hm-badge-info";
    return "hm-badge-warning";
  }

  async function loadDeliveries() {
    const status = el("deliveryStatusFilter")?.value || "";
    const qs = status ? "?status=" + encodeURIComponent(status) : "";
    const res = await fetch("/admin/api/deliveries" + qs, { headers: authHeaders() });
    if (handleUnauthorized(res)) return;
    const payload = await safeJson(res);
    if (!res.ok) return;

    const rows = Array.isArray(payload.data) ? payload.data : [];
    const tbody = el("deliveriesTableBody");
    if (!tbody) return;

    if (!rows.length) {
      tbody.innerHTML = '<tr><td colspan="8" class="muted">Bu filtreye uygun teslimat kaydı yok.</td></tr>';
    } else {
      const esc = HM_ADMIN.escapeHtml;
      tbody.innerHTML = rows
        .map((r) => {
          const addr = r.address || {};
          const addrLine = [addr.neighborhood, addr.district, addr.city].filter(Boolean).join(", ") || addr.fullText || "-";
          let locHtml = '<span class="muted">-</span>';
          if (r.lastLocation && r.lastLocationAt) {
            const lat = Number(r.lastLocation.latitude).toFixed(5);
            const lon = Number(r.lastLocation.longitude).toFixed(5);
            const osm = `https://www.openstreetmap.org/?mlat=${lat}&mlon=${lon}#map=16/${lat}/${lon}`;
            locHtml = `<a href="${osm}" target="_blank" rel="noopener noreferrer" style="color:var(--hm-primary);font-weight:600;">${fmtTime(r.lastLocationAt)} ↗</a>`;
          }
          const duration = r.deliveryDurationMinutes != null ? `${r.deliveryDurationMinutes} dk` : "-";
          return `
            <tr>
              <td><strong>#${esc(r.orderCode || "-")}</strong></td>
              <td>
                <div>${esc(r.customerName || "-")}</div>
                <div class="muted" style="font-size:12px;">${esc(r.customerPhone || "")}</div>
              </td>
              <td><strong>${esc(r.courierName || "Atanmadı")}</strong></td>
              <td>${esc(addrLine)}</td>
              <td><span class="hm-badge ${statusBadgeClass(r.status)}">${esc(r.statusLabel || r.status)}</span></td>
              <td>
                <div style="font-size:12px;">Atama: ${fmtTime(r.assignedAt)}</div>
                <div class="muted" style="font-size:12px;">Çıkış: ${fmtTime(r.outForDeliveryAt)}</div>
              </td>
              <td>${locHtml}</td>
              <td><strong>${esc(duration)}</strong></td>
            </tr>
          `;
        })
        .join("");
    }

    setText("deliveriesUpdatedAt", "Son güncelleme: " + new Date().toLocaleTimeString("tr-TR"));
  }

  document.addEventListener("DOMContentLoaded", () => {
    el("refreshDeliveriesBtn")?.addEventListener("click", loadDeliveries);
    el("deliveryStatusFilter")?.addEventListener("change", loadDeliveries);
    loadDeliveries();
    timer = window.setInterval(loadDeliveries, 10000);
    window.addEventListener("beforeunload", () => {
      if (timer) window.clearInterval(timer);
    });
  });
})();
