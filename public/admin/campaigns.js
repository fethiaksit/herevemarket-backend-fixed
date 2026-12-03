requireAuth();

(function () {
  "use strict";

  const TYPE_LABELS = {
    percentage: "Yüzdelik İndirim",
    fixed_amount: "Sabit Tutarlı İndirim",
    product_discount: "Ürüne Özel İndirim",
    category_discount: "Kategoriye Özel İndirim",
    multi_product: "Çoklu Ürün Kampanyası",
    cart_threshold: "Sepet Tutarına Göre İndirim",
    free_delivery: "Ücretsiz Teslimat",
    happy_hour: "Saatlik Kampanya (Happy Hour)",
  };

  let campaignsCache = [];

  function el(id) {
    return document.getElementById(id);
  }

  function formatDateTime(v) {
    if (!v) return "-";
    const d = new Date(v);
    return Number.isNaN(d.getTime()) ? "-" : d.toLocaleString("tr-TR");
  }

  function toDatetimeLocalValue(v) {
    if (!v) return "";
    const d = new Date(v);
    if (Number.isNaN(d.getTime())) return "";
    const pad = (n) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
  }

  function renderStateBadge(c) {
    if (c.scheduleState === "active") return '<span class="hm-badge hm-badge-success">Aktif</span>';
    if (c.scheduleState === "scheduled") return '<span class="hm-badge hm-badge-info">Zamanlanmış</span>';
    if (c.scheduleState === "outside_hours") return '<span class="hm-badge hm-badge-warning">Saat Aralığı Dışı</span>';
    if (c.scheduleState === "expired") return '<span class="hm-badge hm-badge-warning">Süresi Doldu</span>';
    return '<span class="hm-badge hm-badge-neutral">Pasif</span>';
  }

  function formatDiscountSummary(c) {
    if (c.discountType === "free_delivery" || c.type === "free_delivery") {
      return "Ücretsiz Teslimat";
    }
    if (c.discountType === "fixed_amount") {
      return `${Number(c.discountValue || 0).toFixed(2)} TL İndirim`;
    }
    return `%${Number(c.discountValue || 0)} İndirim`;
  }

  function updateKpis() {
    el("kpiCampTotal").textContent = String(campaignsCache.length);
    el("kpiCampActive").textContent = String(campaignsCache.filter((c) => c.scheduleState === "active").length);
    el("kpiCampScheduled").textContent = String(
      campaignsCache.filter((c) => c.scheduleState === "scheduled" || c.scheduleState === "outside_hours").length
    );
    const usages = campaignsCache.reduce((sum, c) => sum + Number(c.usageCount || 0), 0);
    el("kpiCampUsages").textContent = String(usages);
  }

  function renderTable() {
    const tbody = el("campaignsTableBody");
    if (!campaignsCache.length) {
      tbody.innerHTML = '<tr><td colspan="7" class="muted">Henüz tanımlı kampanya bulunmuyor.</td></tr>';
      return;
    }
    const esc = HM_ADMIN.escapeHtml;
    tbody.innerHTML = campaignsCache
      .map((c) => {
        const conds = [];
        if (c.minCartAmount > 0) conds.push(`Min Sepet: ${Number(c.minCartAmount).toFixed(2)} TL`);
        if (c.maxDiscountAmount > 0) conds.push(`Maks İndirim: ${Number(c.maxDiscountAmount).toFixed(2)} TL`);
        if (c.minQuantity > 0) conds.push(`Min Adet: ${c.minQuantity}`);
        const scopes = [];
        if (c.productIds?.length) scopes.push(`${c.productIds.length} ürün`);
        if (c.categoryIds?.length) scopes.push(`Kategori: ${c.categoryIds.join(", ")}`);
        if (!scopes.length) scopes.push("Tüm Sepet / Genel");
        const hours = c.startHour && c.endHour ? `Saat: ${esc(c.startHour)} - ${esc(c.endHour)}` : "";

        return `
          <tr>
            <td><strong>${c.priority || 0}</strong></td>
            <td>
              <strong>${esc(c.name)}</strong>
              <div class="muted" style="font-size:12px;">${esc(TYPE_LABELS[c.type] || c.type)}</div>
              ${c.description ? `<div class="muted" style="font-size:11.5px;">${esc(c.description)}</div>` : ""}
            </td>
            <td>
              <strong>${esc(formatDiscountSummary(c))}</strong>
              <div class="muted" style="font-size:11.5px;">${esc(conds.join(" • ") || "Alt limit yok")}</div>
            </td>
            <td style="font-size:12px;">
              <div>${esc(scopes.join(" | "))}</div>
              ${hours ? `<div class="muted">${hours}</div>` : ""}
            </td>
            <td style="font-size:12px;">
              <div>Baş: ${formatDateTime(c.startsAt)}</div>
              <div>Bit: ${formatDateTime(c.endsAt)}</div>
            </td>
            <td>
              <div>${renderStateBadge(c)}</div>
              <div class="muted" style="font-size:11.5px;margin-top:4px;">${c.usageCount || 0} sipariş</div>
            </td>
            <td>
              <div style="display:flex;gap:6px;flex-wrap:wrap;">
                <button type="button" class="small ghost btn-edit-camp" data-id="${c.id}">Düzenle</button>
                <button type="button" class="small ghost btn-toggle-camp" data-id="${c.id}" data-next="${c.isActive ? "false" : "true"}">
                  ${c.isActive ? "Pasif Yap" : "Aktif Yap"}
                </button>
                <button type="button" class="small danger btn-del-camp" data-id="${c.id}">Sil</button>
              </div>
            </td>
          </tr>
        `;
      })
      .join("");

    tbody.querySelectorAll(".btn-edit-camp").forEach((b) =>
      b.addEventListener("click", () => populateForm(b.getAttribute("data-id")))
    );
    tbody.querySelectorAll(".btn-toggle-camp").forEach((b) =>
      b.addEventListener("click", () =>
        toggleCampaign(b.getAttribute("data-id"), b.getAttribute("data-next") === "true")
      )
    );
    tbody.querySelectorAll(".btn-del-camp").forEach((b) =>
      b.addEventListener("click", () => deleteCampaign(b.getAttribute("data-id")))
    );
  }

  async function loadCampaigns() {
    el("campaignsStatus").textContent = "Yükleniyor...";
    try {
      const res = await apiFetch("/admin/api/campaigns");
      campaignsCache = Array.isArray(res?.data) ? res.data : [];
      updateKpis();
      renderTable();
      el("campaignsUpdatedAt").textContent = "Son güncelleme: " + new Date().toLocaleTimeString("tr-TR");
      el("campaignsStatus").textContent = `${campaignsCache.length} kampanya`;
    } catch (err) {
      el("campaignsStatus").textContent = "Hata: " + err.message;
    }
  }

  async function toggleCampaign(id, isActive) {
    try {
      await apiFetch(`/admin/api/campaigns/${id}/status`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ isActive }),
      });
      await loadCampaigns();
    } catch (err) {
      alert("Güncellenemedi: " + err.message);
    }
  }

  async function deleteCampaign(id) {
    if (!confirm("Bu kampanyayı silmek istediğinize emin misiniz?")) return;
    try {
      await apiFetch(`/admin/api/campaigns/${id}`, { method: "DELETE" });
      await loadCampaigns();
    } catch (err) {
      alert("Silinemedi: " + err.message);
    }
  }

  function resetForm() {
    el("campaignForm").reset();
    el("campaignEditId").value = "";
    el("campaignFormTitle").textContent = "Yeni Kampanya Oluştur";
    el("campSubmitBtn").textContent = "Kampanyayı Kaydet";
    el("resetCampaignFormBtn").style.display = "none";
    el("campFormMessage").textContent = "";
  }

  function populateForm(id) {
    const c = campaignsCache.find((x) => x.id === id);
    if (!c) return;
    el("campaignEditId").value = c.id;
    el("campName").value = c.name || "";
    el("campType").value = c.type || "percentage";
    el("campDescription").value = c.description || "";
    el("campDiscountType").value = c.discountType || "percentage";
    el("campDiscountValue").value = c.discountValue ?? 0;
    el("campMinCart").value = c.minCartAmount ?? 0;
    el("campMaxDiscount").value = c.maxDiscountAmount ?? 0;
    el("campMinQty").value = c.minQuantity ?? 0;
    el("campPriority").value = c.priority ?? 10;
    el("campProductIds").value = (c.productIds || []).join(", ");
    el("campCategoryIds").value = (c.categoryIds || []).join(", ");
    el("campStartHour").value = c.startHour || "";
    el("campEndHour").value = c.endHour || "";
    el("campStartsAt").value = toDatetimeLocalValue(c.startsAt);
    el("campEndsAt").value = toDatetimeLocalValue(c.endsAt);
    el("campStackable").value = c.stackable ? "true" : "false";
    el("campIsActive").value = c.isActive ? "true" : "false";
    el("campaignFormTitle").textContent = "Kampanyayı Düzenle";
    el("campSubmitBtn").textContent = "Değişiklikleri Kaydet";
    el("resetCampaignFormBtn").style.display = "inline-flex";
    el("campaignForm").scrollIntoView({ behavior: "smooth" });
  }

  el("campType").addEventListener("change", (e) => {
    if (e.target.value === "free_delivery") {
      el("campDiscountType").value = "free_delivery";
      el("campDiscountValue").value = "0";
    } else if (e.target.value === "fixed_amount") {
      el("campDiscountType").value = "fixed_amount";
    }
  });

  el("resetCampaignFormBtn").addEventListener("click", resetForm);
  el("refreshCampaignsBtn").addEventListener("click", loadCampaigns);

  el("campaignForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const msg = el("campFormMessage");
    msg.textContent = "Kaydediliyor...";
    const editId = el("campaignEditId").value.trim();

    const splitCsv = (raw) =>
      String(raw || "")
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);

    const payload = {
      name: el("campName").value.trim(),
      type: el("campType").value,
      description: el("campDescription").value.trim(),
      discountType: el("campDiscountType").value,
      discountValue: Number(el("campDiscountValue").value || 0),
      minCartAmount: Number(el("campMinCart").value || 0),
      maxDiscountAmount: Number(el("campMaxDiscount").value || 0),
      minQuantity: Number(el("campMinQty").value || 0),
      priority: Number(el("campPriority").value || 0),
      productIds: splitCsv(el("campProductIds").value),
      categoryIds: splitCsv(el("campCategoryIds").value),
      startHour: el("campStartHour").value.trim(),
      endHour: el("campEndHour").value.trim(),
      startsAt: el("campStartsAt").value ? new Date(el("campStartsAt").value).toISOString() : "",
      endsAt: el("campEndsAt").value ? new Date(el("campEndsAt").value).toISOString() : "",
      stackable: el("campStackable").value === "true",
      isActive: el("campIsActive").value === "true",
    };

    try {
      await apiFetch(editId ? `/admin/api/campaigns/${editId}` : "/admin/api/campaigns", {
        method: editId ? "PUT" : "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      msg.textContent = editId ? "Kampanya güncellendi." : "Kampanya oluşturuldu.";
      resetForm();
      await loadCampaigns();
    } catch (err) {
      msg.textContent = "Hata: " + (err.message || "Kaydedilemedi");
    }
  });

  loadCampaigns();
})();
