requireAuth();

(function () {
  "use strict";

  const SEG_LABELS = {
    new_customers: "Yeni",
    regular_customers: "Düzenli",
    inactive_customers: "Uzun Süredir Yok",
    high_value_customers: "Yüksek Hacim",
  };

  let currentPage = 1;
  let totalPages = 1;

  function el(id) {
    return document.getElementById(id);
  }

  function formatDateTime(v) {
    if (!v) return "-";
    const d = new Date(v);
    return Number.isNaN(d.getTime()) ? "-" : d.toLocaleString("tr-TR");
  }

  function formatMoney(v) {
    return `${Number(v || 0).toLocaleString("tr-TR", { minimumFractionDigits: 2, maximumFractionDigits: 2 })} TL`;
  }

  async function loadCustomers() {
    const q = encodeURIComponent(el("custSearchInput").value.trim());
    const seg = encodeURIComponent(el("custSegmentSelect").value);
    const consent = encodeURIComponent(el("custConsentSelect").value);
    try {
      const res = await apiFetch(
        `/admin/api/customers?page=${currentPage}&limit=15&q=${q}&segment=${seg}&marketingConsent=${consent}`
      );
      const list = Array.isArray(res?.data) ? res.data : [];
      const counts = res?.segmentCounts || {};
      const rules = res?.segmentRules || {};
      const pag = res?.pagination || { page: 1, totalPages: 1, total: 0 };

      el("segNewCount").textContent = String(counts.new_customers ?? 0);
      el("segRegularCount").textContent = String(counts.regular_customers ?? 0);
      el("segInactiveCount").textContent = String(counts.inactive_customers ?? 0);
      el("segHighValueCount").textContent = String(counts.high_value_customers ?? 0);

      if (rules.newCustomerDays) el("ruleNewDays").value = rules.newCustomerDays;
      if (rules.regularMinOrders) el("ruleRegularOrders").value = rules.regularMinOrders;
      if (rules.inactiveDays) el("ruleInactiveDays").value = rules.inactiveDays;
      if (rules.highValueMinSpend) el("ruleHighValueSpend").value = rules.highValueMinSpend;

      totalPages = pag.totalPages || 1;
      el("custPaginationInfo").textContent = `Toplam ${pag.total || 0} müşteri • Sayfa ${pag.page || 1} / ${totalPages}`;
      el("custPrevBtn").disabled = currentPage <= 1;
      el("custNextBtn").disabled = currentPage >= totalPages;

      renderTable(list);
      el("customersUpdatedAt").textContent = "Son güncelleme: " + new Date().toLocaleTimeString("tr-TR");
    } catch (err) {
      el("customersTableBody").innerHTML = `<tr><td colspan="7" class="muted">Hata: ${HM_ADMIN.escapeHtml(err.message)}</td></tr>`;
    }
  }

  function renderTable(list) {
    const tbody = el("customersTableBody");
    if (!list.length) {
      tbody.innerHTML = '<tr><td colspan="7" class="muted">Kriterlere uyan müşteri bulunamadı.</td></tr>';
      return;
    }
    const esc = HM_ADMIN.escapeHtml;
    tbody.innerHTML = list
      .map((u) => {
        const segBadges = (u.segments || [])
          .map((s) => `<span class="hm-badge hm-badge-info" style="margin-right:4px;">${esc(SEG_LABELS[s] || s)}</span>`)
          .join("");
        const consentBadge = u.marketingConsent
          ? '<span class="hm-badge hm-badge-success">Pazarlama Açık</span>'
          : '<span class="hm-badge hm-badge-neutral">Pazarlama Kapalı</span>';
        const activeBadge = u.isActive
          ? '<span class="hm-badge hm-badge-success">Aktif</span>'
          : '<span class="hm-badge hm-badge-error">Askıda</span>';

        return `
          <tr>
            <td>
              <strong>${esc(u.name || "-")}</strong>
              <div class="muted" style="font-size:12px;">${esc(u.email || "-")}</div>
              ${u.phone ? `<div class="muted" style="font-size:12px;">${esc(u.phone)}</div>` : ""}
            </td>
            <td style="font-size:12px;">${formatDateTime(u.createdAt)}</td>
            <td style="font-size:12px;">
              <div><strong>${u.totalOrders || 0}</strong> sipariş (${u.completedOrders || 0} teslim)</div>
              <div style="color:var(--hm-primary);font-weight:700;">${formatMoney(u.completedSpend)}</div>
            </td>
            <td style="font-size:12px;">${formatDateTime(u.lastOrderAt)}</td>
            <td style="font-size:12px;">
              <div style="margin-bottom:4px;">${segBadges || "-"}</div>
              <div>${consentBadge}</div>
            </td>
            <td>${activeBadge}</td>
            <td>
              <div style="display:flex;gap:6px;flex-wrap:wrap;">
                <button type="button" class="small ghost btn-cust-detail" data-id="${u.id}">Detay</button>
                <button type="button" class="small ${u.isActive ? "danger" : "ghost"} btn-cust-toggle" data-id="${u.id}" data-next="${u.isActive ? "false" : "true"}">
                  ${u.isActive ? "Askıya Al" : "Aktifleştir"}
                </button>
              </div>
            </td>
          </tr>
        `;
      })
      .join("");

    tbody.querySelectorAll(".btn-cust-detail").forEach((b) =>
      b.addEventListener("click", () => loadCustomerDetail(b.getAttribute("data-id")))
    );
    tbody.querySelectorAll(".btn-cust-toggle").forEach((b) =>
      b.addEventListener("click", async () => {
        await apiFetch(`/admin/api/customers/${b.getAttribute("data-id")}/status`, {
          method: "PATCH",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ isActive: b.getAttribute("data-next") === "true" }),
        });
        await loadCustomers();
      })
    );
  }

  async function loadCustomerDetail(id) {
    const box = el("customerDetailBox");
    box.innerHTML = "Yükleniyor...";
    try {
      const res = await apiFetch(`/admin/api/customers/${id}`);
      const c = res?.data || {};
      const orders = Array.isArray(res?.orders) ? res.orders : [];
      const esc = HM_ADMIN.escapeHtml;
      const rows = orders.length
        ? orders
            .map(
              (o) => `
            <div style="padding:8px 0;border-bottom:1px solid var(--hm-border);font-size:12.5px;">
              <div style="display:flex;justify-content:space-between;">
                <strong>#${esc(o.orderCode)} (${esc(o.status)})</strong>
                <strong>${formatMoney(o.totalPrice)}</strong>
              </div>
              <div class="muted">${formatDateTime(o.createdAt)} • ${o.itemCount} kalem${o.couponCode ? ` • Kupon: ${esc(o.couponCode)}` : ""}</div>
            </div>`
            )
            .join("")
        : '<div class="muted">Sipariş kaydı bulunmuyor.</div>';

      box.innerHTML = `
        <div style="margin-bottom:10px;">
          <strong>${esc(c.name || "-")}</strong> (${esc(c.email || "-")})
          <div class="muted" style="font-size:12px;">Tamamlanan Harcama: ${formatMoney(c.completedSpend)} • Toplam Sipariş: ${c.totalOrders}</div>
        </div>
        <div style="max-height:280px;overflow-y:auto;">${rows}</div>
      `;
    } catch (err) {
      box.textContent = "Hata: " + err.message;
    }
  }

  el("custSearchInput").addEventListener("input", () => {
    currentPage = 1;
    loadCustomers();
  });
  el("custSegmentSelect").addEventListener("change", () => {
    currentPage = 1;
    loadCustomers();
  });
  el("custConsentSelect").addEventListener("change", () => {
    currentPage = 1;
    loadCustomers();
  });
  el("custPrevBtn").addEventListener("click", () => {
    if (currentPage > 1) {
      currentPage--;
      loadCustomers();
    }
  });
  el("custNextBtn").addEventListener("click", () => {
    if (currentPage < totalPages) {
      currentPage++;
      loadCustomers();
    }
  });
  el("refreshCustomersBtn").addEventListener("click", loadCustomers);

  el("segmentRulesForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const msg = el("segmentRulesMsg");
    msg.textContent = "Güncelleniyor...";
    try {
      await apiFetch("/admin/api/customers/segment-rules", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          newCustomerDays: Number(el("ruleNewDays").value),
          regularMinOrders: Number(el("ruleRegularOrders").value),
          inactiveDays: Number(el("ruleInactiveDays").value),
          highValueMinSpend: Number(el("ruleHighValueSpend").value),
        }),
      });
      msg.textContent = "Müşteri grup kriterleri kaydedildi.";
      await loadCustomers();
    } catch (err) {
      msg.textContent = "Hata: " + err.message;
    }
  });

  loadCustomers();
})();
