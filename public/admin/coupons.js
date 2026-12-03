requireAuth();

(function () {
  "use strict";

  let couponsCache = [];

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

  function renderTable() {
    const tbody = el("couponsTableBody");
    if (!couponsCache.length) {
      tbody.innerHTML = '<tr><td colspan="7" class="muted">Henüz tanımlı kupon bulunmuyor.</td></tr>';
      return;
    }
    const esc = HM_ADMIN.escapeHtml;
    const now = Date.now();
    tbody.innerHTML = couponsCache
      .map((c) => {
        const discText =
          c.discountType === "percentage"
            ? `%${c.discountValue}${c.maxDiscountAmount > 0 ? ` (Maks ${c.maxDiscountAmount} TL)` : ""}`
            : `${Number(c.discountValue).toFixed(2)} TL`;
        const conds = [];
        if (c.minCartAmount > 0) conds.push(`Min Sepet: ${Number(c.minCartAmount).toFixed(2)} TL`);
        if (c.firstOrderOnly) conds.push("İlk Sipariş");
        if (c.perUserLimit > 0) conds.push(`Kişi Başı: ${c.perUserLimit}`);
        if (c.categoryIds?.length) conds.push(`Kategori: ${c.categoryIds.join(", ")}`);
        if (c.productIds?.length) conds.push(`${c.productIds.length} ürün`);
        const expired = c.endsAt && new Date(c.endsAt).getTime() < now;
        const limitFull = c.totalUsageLimit > 0 && c.usedCount >= c.totalUsageLimit;
        let badge = '<span class="hm-badge hm-badge-success">Aktif</span>';
        if (!c.isActive) badge = '<span class="hm-badge hm-badge-neutral">Pasif</span>';
        else if (expired) badge = '<span class="hm-badge hm-badge-warning">Süresi Doldu</span>';
        else if (limitFull) badge = '<span class="hm-badge hm-badge-warning">Kota Doldu</span>';

        return `
          <tr>
            <td>
              <code style="font-weight:700;font-size:13px;">${esc(c.code)}</code>
              <div class="muted" style="font-size:12px;">${esc(c.title || "")}</div>
            </td>
            <td><strong>${esc(discText)}</strong></td>
            <td style="font-size:12px;">${esc(conds.join(" • ") || "Genel")}</td>
            <td>
              <strong>${c.usedCount || 0}</strong> / ${c.totalUsageLimit > 0 ? c.totalUsageLimit : "∞"}
            </td>
            <td style="font-size:12px;">
              <div>Baş: ${formatDateTime(c.startsAt)}</div>
              <div>Bit: ${formatDateTime(c.endsAt)}</div>
            </td>
            <td>${badge}</td>
            <td>
              <div style="display:flex;gap:6px;flex-wrap:wrap;">
                <button type="button" class="small ghost btn-edit-cup" data-id="${c.id}">Düzenle</button>
                <button type="button" class="small ghost btn-toggle-cup" data-id="${c.id}" data-next="${c.isActive ? "false" : "true"}">
                  ${c.isActive ? "Pasif Yap" : "Aktif Yap"}
                </button>
                <button type="button" class="small danger btn-del-cup" data-id="${c.id}">Sil</button>
              </div>
            </td>
          </tr>
        `;
      })
      .join("");

    tbody.querySelectorAll(".btn-edit-cup").forEach((b) =>
      b.addEventListener("click", () => populateForm(b.getAttribute("data-id")))
    );
    tbody.querySelectorAll(".btn-toggle-cup").forEach((b) =>
      b.addEventListener("click", async () => {
        await apiFetch(`/admin/api/coupons/${b.getAttribute("data-id")}/status`, {
          method: "PATCH",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ isActive: b.getAttribute("data-next") === "true" }),
        });
        await loadCoupons();
      })
    );
    tbody.querySelectorAll(".btn-del-cup").forEach((b) =>
      b.addEventListener("click", async () => {
        if (!confirm("Bu kuponu silmek istediğinize emin misiniz?")) return;
        await apiFetch(`/admin/api/coupons/${b.getAttribute("data-id")}`, { method: "DELETE" });
        await loadCoupons();
      })
    );
  }

  async function loadCoupons() {
    try {
      const res = await apiFetch("/admin/api/coupons");
      couponsCache = Array.isArray(res?.data) ? res.data : [];
      el("kpiCouponTotal").textContent = String(couponsCache.length);
      el("kpiCouponActive").textContent = String(couponsCache.filter((c) => c.isActive).length);
      el("kpiCouponUsed").textContent = String(
        couponsCache.reduce((sum, c) => sum + Number(c.usedCount || 0), 0)
      );
      el("kpiCouponFirstOrder").textContent = String(
        couponsCache.filter((c) => c.firstOrderOnly).length
      );
      renderTable();
      el("couponsUpdatedAt").textContent = "Son güncelleme: " + new Date().toLocaleTimeString("tr-TR");
    } catch (err) {
      el("couponsUpdatedAt").textContent = "Hata: " + err.message;
    }
  }

  function resetForm() {
    el("couponForm").reset();
    el("couponEditId").value = "";
    el("couponFormTitle").textContent = "Yeni Kupon Oluştur";
    el("cupSubmitBtn").textContent = "Kuponu Kaydet";
    el("resetCouponFormBtn").style.display = "none";
    el("cupFormMsg").textContent = "";
  }

  function populateForm(id) {
    const c = couponsCache.find((x) => x.id === id);
    if (!c) return;
    el("couponEditId").value = c.id;
    el("cupCode").value = c.code || "";
    el("cupTitle").value = c.title || "";
    el("cupDesc").value = c.description || "";
    el("cupDiscountType").value = c.discountType || "fixed_amount";
    el("cupDiscountValue").value = c.discountValue ?? 0;
    el("cupMinCart").value = c.minCartAmount ?? 0;
    el("cupMaxDiscount").value = c.maxDiscountAmount ?? 0;
    el("cupTotalLimit").value = c.totalUsageLimit ?? 0;
    el("cupPerUserLimit").value = c.perUserLimit ?? 0;
    el("cupProductIds").value = (c.productIds || []).join(", ");
    el("cupCategoryIds").value = (c.categoryIds || []).join(", ");
    el("cupStartsAt").value = toDatetimeLocalValue(c.startsAt);
    el("cupEndsAt").value = toDatetimeLocalValue(c.endsAt);
    el("cupFirstOrder").value = c.firstOrderOnly ? "true" : "false";
    el("cupIsActive").value = c.isActive ? "true" : "false";
    el("couponFormTitle").textContent = "Kuponu Düzenle";
    el("cupSubmitBtn").textContent = "Değişiklikleri Kaydet";
    el("resetCouponFormBtn").style.display = "inline-flex";
    el("couponForm").scrollIntoView({ behavior: "smooth" });
  }

  el("resetCouponFormBtn").addEventListener("click", resetForm);
  el("refreshCouponsBtn").addEventListener("click", loadCoupons);

  el("couponForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const msg = el("cupFormMsg");
    msg.textContent = "Kaydediliyor...";
    const editId = el("couponEditId").value.trim();
    const splitCsv = (raw) =>
      String(raw || "")
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);

    const payload = {
      code: el("cupCode").value.trim().toUpperCase(),
      title: el("cupTitle").value.trim(),
      description: el("cupDesc").value.trim(),
      discountType: el("cupDiscountType").value,
      discountValue: Number(el("cupDiscountValue").value || 0),
      minCartAmount: Number(el("cupMinCart").value || 0),
      maxDiscountAmount: Number(el("cupMaxDiscount").value || 0),
      totalUsageLimit: Number(el("cupTotalLimit").value || 0),
      perUserLimit: Number(el("cupPerUserLimit").value || 0),
      productIds: splitCsv(el("cupProductIds").value),
      categoryIds: splitCsv(el("cupCategoryIds").value),
      startsAt: el("cupStartsAt").value ? new Date(el("cupStartsAt").value).toISOString() : "",
      endsAt: el("cupEndsAt").value ? new Date(el("cupEndsAt").value).toISOString() : "",
      firstOrderOnly: el("cupFirstOrder").value === "true",
      isActive: el("cupIsActive").value === "true",
    };

    try {
      await apiFetch(editId ? `/admin/api/coupons/${editId}` : "/admin/api/coupons", {
        method: editId ? "PUT" : "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      msg.textContent = editId ? "Kupon güncellendi." : "Kupon oluşturuldu.";
      resetForm();
      await loadCoupons();
    } catch (err) {
      msg.textContent = "Hata: " + (err.message || "Kaydedilemedi");
    }
  });

  loadCoupons();
})();
