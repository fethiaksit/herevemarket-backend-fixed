requireAuth();

(function () {
  "use strict";

  const TARGET_LABELS = {
    none: "Yönlendirme Yok",
    campaign: "Kampanya",
    category: "Kategori",
    product: "Ürün",
  };

  let slidersCache = [];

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

  function renderScheduleBadge(s) {
    if (s.scheduleState === "active") {
      return '<span class="hm-badge hm-badge-success">Yayında</span>';
    }
    if (s.scheduleState === "scheduled") {
      return '<span class="hm-badge hm-badge-info">Zamanlanmış</span>';
    }
    if (s.scheduleState === "expired") {
      return '<span class="hm-badge hm-badge-warning">Süresi Doldu</span>';
    }
    return '<span class="hm-badge hm-badge-neutral">Pasif</span>';
  }

  function updateKpis() {
    const total = slidersCache.length;
    const live = slidersCache.filter((s) => s.scheduleState === "active").length;
    const scheduled = slidersCache.filter((s) => s.scheduleState === "scheduled").length;
    const inactive = total - live - scheduled;
    el("kpiSliderTotal").textContent = String(total);
    el("kpiSliderLive").textContent = String(live);
    el("kpiSliderScheduled").textContent = String(scheduled);
    el("kpiSliderInactive").textContent = String(inactive);
  }

  function renderTable() {
    const tbody = el("slidersTableBody");
    if (!tbody) return;
    if (!slidersCache.length) {
      tbody.innerHTML = '<tr><td colspan="6" class="muted">Henüz slider bulunmuyor.</td></tr>';
      return;
    }

    const esc = HM_ADMIN.escapeHtml;
    tbody.innerHTML = slidersCache
      .map((s, idx) => {
        const imgUrl = s.imageUrl || (s.imagePath ? "/public/" + s.imagePath : "");
        const targetText = TARGET_LABELS[s.targetType] || s.targetType || "Yönlendirme Yok";
        const targetMeta = s.targetLabel || s.targetId ? ` (${esc(s.targetLabel || s.targetId)})` : "";
        return `
          <tr>
            <td>
              <div style="display:flex;align-items:center;gap:4px;">
                <strong>#${s.sortOrder}</strong>
                <button type="button" class="small ghost btn-move-up" data-idx="${idx}" ${idx === 0 ? "disabled" : ""} title="Yukarı taşı">↑</button>
                <button type="button" class="small ghost btn-move-down" data-idx="${idx}" ${idx === slidersCache.length - 1 ? "disabled" : ""} title="Aşağı taşı">↓</button>
              </div>
            </td>
            <td>
              <img class="slider-thumb-3x2" src="${esc(imgUrl)}" alt="${esc(s.title)}" />
              <div class="muted" style="font-size:11px;margin-top:4px;">${s.imageWidth || 1536}×${s.imageHeight || 1024}</div>
            </td>
            <td>
              <strong>${esc(s.title)}</strong>
              ${s.subtitle ? `<div class="muted" style="font-size:12px;">${esc(s.subtitle)}</div>` : ""}
              <div class="muted" style="font-size:12px;margin-top:4px;">Yönlendirme: ${esc(targetText)}${targetMeta}</div>
            </td>
            <td style="font-size:12px;">
              <div>Başlangıç: ${formatDateTime(s.startsAt)}</div>
              <div>Bitiş: ${formatDateTime(s.endsAt)}</div>
            </td>
            <td>${renderScheduleBadge(s)}</td>
            <td>
              <div style="display:flex;gap:6px;flex-wrap:wrap;">
                <button type="button" class="small ghost btn-edit-slider" data-id="${s.id}">Düzenle</button>
                <button type="button" class="small ghost btn-toggle-slider" data-id="${s.id}" data-next="${s.isActive ? "false" : "true"}">
                  ${s.isActive ? "Pasif Yap" : "Aktif Yap"}
                </button>
                <button type="button" class="small danger btn-delete-slider" data-id="${s.id}">Sil</button>
              </div>
            </td>
          </tr>
        `;
      })
      .join("");

    tbody.querySelectorAll(".btn-move-up").forEach((btn) =>
      btn.addEventListener("click", () => moveSlider(Number(btn.getAttribute("data-idx")), -1))
    );
    tbody.querySelectorAll(".btn-move-down").forEach((btn) =>
      btn.addEventListener("click", () => moveSlider(Number(btn.getAttribute("data-idx")), 1))
    );
    tbody.querySelectorAll(".btn-edit-slider").forEach((btn) =>
      btn.addEventListener("click", () => populateEditForm(btn.getAttribute("data-id")))
    );
    tbody.querySelectorAll(".btn-toggle-slider").forEach((btn) =>
      btn.addEventListener("click", () =>
        toggleSlider(btn.getAttribute("data-id"), btn.getAttribute("data-next") === "true")
      )
    );
    tbody.querySelectorAll(".btn-delete-slider").forEach((btn) =>
      btn.addEventListener("click", () => deleteSlider(btn.getAttribute("data-id")))
    );
  }

  async function loadSliders() {
    el("slidersStatus").textContent = "Yükleniyor...";
    try {
      const res = await apiFetch("/admin/api/sliders");
      slidersCache = Array.isArray(res?.data) ? res.data : [];
      updateKpis();
      renderTable();
      el("slidersUpdatedAt").textContent = "Son güncelleme: " + new Date().toLocaleTimeString("tr-TR");
      el("slidersStatus").textContent = `${slidersCache.length} slider listelendi`;
    } catch (err) {
      el("slidersStatus").textContent = "Hata: " + (err.message || "Sliderlar alınamadı");
    }
  }

  async function moveSlider(idx, delta) {
    const target = idx + delta;
    if (target < 0 || target >= slidersCache.length) return;
    const reordered = [...slidersCache];
    const [moved] = reordered.splice(idx, 1);
    reordered.splice(target, 0, moved);
    const orderedIds = reordered.map((s) => s.id);
    try {
      await apiFetch("/admin/api/sliders/reorder", {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ orderedIds }),
      });
      await loadSliders();
    } catch (err) {
      alert("Sıralama güncellenemedi: " + err.message);
    }
  }

  async function toggleSlider(id, nextActive) {
    try {
      await apiFetch(`/admin/api/sliders/${id}/status`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ isActive: nextActive }),
      });
      await loadSliders();
    } catch (err) {
      alert("Durum güncellenemedi: " + err.message);
    }
  }

  async function deleteSlider(id) {
    if (!confirm("Bu sliderı silmek istediğinize emin misiniz?")) return;
    try {
      await apiFetch(`/admin/api/sliders/${id}`, { method: "DELETE" });
      await loadSliders();
    } catch (err) {
      alert("Slider silinemedi: " + err.message);
    }
  }

  function resetForm() {
    el("sliderForm").reset();
    el("sliderEditId").value = "";
    el("sliderFormTitle").textContent = "Yeni Slider Ekle";
    el("sliderSubmitBtn").textContent = "Slider Kaydet";
    el("resetSliderFormBtn").style.display = "none";
    el("sliderSortOrder").value = String(slidersCache.length + 1);
    el("sliderLivePreviewImg").src = "/public/uploads/sliders/slider9.png";
    el("sliderFormMessage").textContent = "";
  }

  function populateEditForm(id) {
    const s = slidersCache.find((item) => item.id === id);
    if (!s) return;
    el("sliderEditId").value = s.id;
    el("sliderTitle").value = s.title || "";
    el("sliderSubtitle").value = s.subtitle || "";
    el("sliderImagePath").value = s.imagePath || "";
    el("sliderTargetType").value = s.targetType || "none";
    el("sliderTargetId").value = s.targetId || "";
    el("sliderTargetLabel").value = s.targetLabel || "";
    el("sliderStartsAt").value = toDatetimeLocalValue(s.startsAt);
    el("sliderEndsAt").value = toDatetimeLocalValue(s.endsAt);
    el("sliderSortOrder").value = String(s.sortOrder || 1);
    el("sliderIsActive").value = s.isActive ? "true" : "false";
    el("sliderLivePreviewImg").src = s.imageUrl || "/public/uploads/sliders/slider9.png";
    el("sliderFormTitle").textContent = "Slider Düzenle";
    el("sliderSubmitBtn").textContent = "Değişiklikleri Kaydet";
    el("resetSliderFormBtn").style.display = "inline-flex";
    el("sliderForm").scrollIntoView({ behavior: "smooth" });
  }

  el("sliderImageFile").addEventListener("change", (e) => {
    const file = e.target.files?.[0];
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      el("sliderLivePreviewImg").src = reader.result;
    };
    reader.readAsDataURL(file);
  });

  el("sliderImagePath").addEventListener("input", (e) => {
    const v = e.target.value.trim();
    if (v) {
      el("sliderLivePreviewImg").src = v.startsWith("http") || v.startsWith("/public/") ? v : "/public/" + v;
    }
  });

  el("resetSliderFormBtn").addEventListener("click", resetForm);
  el("refreshSlidersBtn").addEventListener("click", loadSliders);

  el("sliderForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const msg = el("sliderFormMessage");
    msg.textContent = "Kaydediliyor...";
    const editId = el("sliderEditId").value.trim();
    const formData = new FormData(e.target);

    const url = editId ? `/admin/api/sliders/${editId}` : "/admin/api/sliders";
    const method = editId ? "PUT" : "POST";
    try {
      await apiFetch(url, { method, body: formData });
      msg.textContent = editId ? "Slider güncellendi." : "Yeni slider oluşturuldu.";
      resetForm();
      await loadSliders();
    } catch (err) {
      msg.textContent = "Hata: " + (err.message || "Kaydedilemedi");
    }
  });

  loadSliders();
})();
