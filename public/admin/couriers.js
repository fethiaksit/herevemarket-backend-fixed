requireAuth();

(function () {
  "use strict";

  const VEHICLE_LABELS = {
    motosiklet: "Motosiklet",
    otomobil: "Otomobil",
    bisiklet: "Bisiklet",
    yaya: "Yaya",
  };

  let couriersCache = [];
  let autoRefreshTimer = null;

  function el(id) {
    return document.getElementById(id);
  }

  function formatTime(v) {
    if (!v) return "-";
    const d = new Date(v);
    return Number.isNaN(d.getTime()) ? "-" : d.toLocaleString("tr-TR");
  }

  function renderStatusBadges(c) {
    if (!c.isActive) {
      return '<span class="hm-badge hm-badge-error">Pasif</span>';
    }
    if ((c.activeOrders || 0) > 0) {
      return '<span class="hm-badge hm-badge-info">Teslimatta</span>';
    }
    if (c.isOnline && c.isAvailable) {
      return '<span class="hm-badge hm-badge-success">Müsait</span>';
    }
    if (c.isOnline) {
      return '<span class="hm-badge hm-badge-warning">Çevrimiçi (Meşgul)</span>';
    }
    return '<span class="hm-badge hm-badge-neutral">Çevrimdışı</span>';
  }

  function renderLocationCell(c) {
    if (!c.lastLocation || !c.lastLocationAt) {
      return '<span class="muted">Konum yok</span>';
    }
    const lat = Number(c.lastLocation.latitude).toFixed(5);
    const lon = Number(c.lastLocation.longitude).toFixed(5);
    const osm = `https://www.openstreetmap.org/?mlat=${lat}&mlon=${lon}#map=16/${lat}/${lon}`;
    return `
      <div><a href="${osm}" target="_blank" rel="noopener noreferrer" style="color:var(--hm-primary);font-weight:600;">${lat}, ${lon} ↗</a></div>
      <div class="muted" style="font-size:11.5px;">${formatTime(c.lastLocationAt)}</div>
    `;
  }

  function renderTable() {
    const tbody = el("couriersTableBody");
    if (!tbody) return;
    if (!couriersCache.length) {
      tbody.innerHTML = '<tr><td colspan="7" class="muted">Henüz kurye hesabı bulunmuyor.</td></tr>';
      return;
    }

    tbody.innerHTML = couriersCache
      .map((c) => {
        const esc = HM_ADMIN.escapeHtml;
        const vLabel = VEHICLE_LABELS[c.vehicleType] || c.vehicleType || "-";
        return `
          <tr>
            <td><strong>${esc(c.name || "-")}</strong></td>
            <td>
              <div>${esc(c.phone || "-")}</div>
              <div class="muted" style="font-size:12px;">${esc(c.email || "-")}</div>
            </td>
            <td>${esc(vLabel)}</td>
            <td>${renderStatusBadges(c)}</td>
            <td><strong>${c.activeOrders || 0}</strong> aktif • ${c.todayDeliveries || 0} bugün • ${c.totalDeliveries || 0} toplam</td>
            <td>${renderLocationCell(c)}</td>
            <td>
              <div style="display:flex;gap:6px;flex-wrap:wrap;">
                <button type="button" class="small ghost btn-edit-courier" data-id="${c.id}">Düzenle</button>
                <button type="button" class="small ${c.isActive ? "danger" : ""}" data-toggle-id="${c.id}" data-next-active="${c.isActive ? "false" : "true"}">
                  ${c.isActive ? "Pasifleştir" : "Aktifleştir"}
                </button>
              </div>
            </td>
          </tr>
        `;
      })
      .join("");

    tbody.querySelectorAll(".btn-edit-courier").forEach((btn) => {
      btn.addEventListener("click", () => openEditCourier(btn.getAttribute("data-id")));
    });
    tbody.querySelectorAll("[data-toggle-id]").forEach((btn) => {
      btn.addEventListener("click", () =>
        toggleCourierStatus(btn.getAttribute("data-toggle-id"), btn.getAttribute("data-next-active") === "true")
      );
    });
  }

  function openEditCourier(id) {
    const c = couriersCache.find((item) => item.id === id);
    if (!c) return;
    el("editCourierEmpty").style.display = "none";
    const form = el("editCourierForm");
    form.style.display = "grid";
    form.elements.id.value = c.id;
    form.elements.name.value = c.name || "";
    form.elements.email.value = c.email || "";
    form.elements.phone.value = c.phone || "";
    form.elements.vehicleType.value = c.vehicleType || "motosiklet";
    form.elements.password.value = "";
    el("editCourierCard")?.scrollIntoView({ behavior: "smooth", block: "nearest" });
  }

  async function toggleCourierStatus(id, nextActive) {
    if (!nextActive && !confirm("Bu kuryeyi pasifleştirmek istediğinize emin misiniz? Aktif oturumları hemen iptal edilir.")) {
      return;
    }
    const res = await fetch(`/admin/api/couriers/${id}/status`, {
      method: "PATCH",
      headers: authHeaders(),
      body: JSON.stringify({ isActive: nextActive }),
    });
    if (handleUnauthorized(res)) return;
    if (!res.ok) {
      const p = await safeJson(res);
      showToast((p && p.message) || "Durum güncellenemedi.", "error");
      return;
    }
    showToast(nextActive ? "Kurye aktifleştirildi." : "Kurye pasifleştirildi ve oturumları kapatıldı.", "success");
    await loadCouriers();
  }

  async function loadCouriers() {
    const res = await fetch("/admin/api/couriers", { headers: authHeaders() });
    if (handleUnauthorized(res)) return;
    const payload = await safeJson(res);
    if (!res.ok) {
      setText("couriersStatus", "Kuryeler yüklenemedi.");
      return;
    }
    const s = payload.summary || {};
    couriersCache = Array.isArray(payload.data) ? payload.data : [];

    setText("kpiCourierTotal", String(s.total ?? 0));
    setText("kpiCourierActive", String(s.active ?? 0));
    setText("kpiCourierAvailable", String(s.available ?? 0));
    setText("kpiCourierOnDelivery", String(s.onDelivery ?? 0));
    setText("kpiCourierOffline", String(s.offline ?? 0));
    setText("kpiCourierTodayDeliveries", String(s.todayDeliveries ?? 0));
    setText("couriersUpdatedAt", "Son güncelleme: " + new Date().toLocaleTimeString("tr-TR"));
    setText("couriersStatus", "");
    renderTable();
  }

  document.addEventListener("DOMContentLoaded", () => {
    el("refreshCouriersBtn")?.addEventListener("click", loadCouriers);
    el("cancelEditCourierBtn")?.addEventListener("click", () => {
      el("editCourierForm").style.display = "none";
      el("editCourierEmpty").style.display = "block";
    });

    el("createCourierForm")?.addEventListener("submit", async (e) => {
      e.preventDefault();
      const fd = new FormData(e.target);
      const res = await fetch("/admin/api/couriers", {
        method: "POST",
        headers: authHeaders(),
        body: JSON.stringify({
          name: String(fd.get("name") || "").trim(),
          email: String(fd.get("email") || "").trim(),
          phone: String(fd.get("phone") || "").trim(),
          vehicleType: String(fd.get("vehicleType") || "motosiklet"),
          password: String(fd.get("password") || ""),
        }),
      });
      if (handleUnauthorized(res)) return;
      const p = await safeJson(res);
      if (!res.ok) {
        showToast((p && (p.message || p.error)) || "Kurye oluşturulamadı.", "error");
        return;
      }
      e.target.reset();
      showToast("Yeni kurye hesabı oluşturuldu.", "success");
      await loadCouriers();
    });

    el("editCourierForm")?.addEventListener("submit", async (e) => {
      e.preventDefault();
      const fd = new FormData(e.target);
      const id = String(fd.get("id") || "");
      const body = {
        name: String(fd.get("name") || "").trim(),
        email: String(fd.get("email") || "").trim(),
        phone: String(fd.get("phone") || "").trim(),
        vehicleType: String(fd.get("vehicleType") || "motosiklet"),
      };
      const pwd = String(fd.get("password") || "");
      if (pwd) body.password = pwd;

      const res = await fetch(`/admin/api/couriers/${id}`, {
        method: "PUT",
        headers: authHeaders(),
        body: JSON.stringify(body),
      });
      if (handleUnauthorized(res)) return;
      const p = await safeJson(res);
      if (!res.ok) {
        showToast((p && (p.message || p.error)) || "Kurye güncellenemedi.", "error");
        return;
      }
      e.target.elements.password.value = "";
      showToast("Kurye bilgileri güncellendi.", "success");
      await loadCouriers();
    });

    loadCouriers();
    autoRefreshTimer = window.setInterval(loadCouriers, 15000);
    window.addEventListener("beforeunload", () => {
      if (autoRefreshTimer) window.clearInterval(autoRefreshTimer);
    });
  });
})();
