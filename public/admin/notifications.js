requireAuth();

(function () {
  "use strict";

  const SEGMENT_LABELS = {
    all_opted_in: "Tüm İzinli Müşteriler",
    new_customers: "Yeni Müşteriler",
    regular_customers: "Düzenli Müşteriler",
    inactive_customers: "Uzun Süredir Sipariş Vermeyenler",
    high_value_customers: "Yüksek Hacimli Müşteriler",
    all_active_users: "Tüm Aktif Müşteriler",
  };

  let notifsCache = [];

  function el(id) {
    return document.getElementById(id);
  }

  function formatDateTime(v) {
    if (!v) return "-";
    const d = new Date(v);
    return Number.isNaN(d.getTime()) ? "-" : d.toLocaleString("tr-TR");
  }

  function renderStatusBadge(n) {
    switch (n.status) {
      case "dispatched":
        return '<span class="hm-badge hm-badge-success">Gönderildi</span>';
      case "scheduled":
        return '<span class="hm-badge hm-badge-info">Zamanlandı</span>';
      case "in_app_only_push_unconfigured":
        return '<span class="hm-badge hm-badge-warning">Uygulama İçi (APNs/FCM Yok)</span>';
      case "no_eligible_recipients":
        return '<span class="hm-badge hm-badge-neutral">İzinli Alıcı Yok</span>';
      case "partially_dispatched":
        return '<span class="hm-badge hm-badge-warning">Kısmi Gönderim</span>';
      default:
        return '<span class="hm-badge hm-badge-error">Başarısız</span>';
    }
  }

  function renderPushConfig(cfg) {
    if (!cfg) return;
    const badge = cfg.remotePushReady
      ? '<span class="hm-badge hm-badge-success" style="margin-right:8px;">APNs/FCM Aktif</span>'
      : '<span class="hm-badge hm-badge-warning" style="margin-right:8px;">Uzak Push Yapılandırılmadı</span>';
    el("pushConfigText").innerHTML = badge + HM_ADMIN.escapeHtml(cfg.explanation || "");
  }

  function renderTable() {
    const tbody = el("notifsTableBody");
    if (!notifsCache.length) {
      tbody.innerHTML = '<tr><td colspan="6" class="muted">Henüz bildirim kaydı bulunmuyor.</td></tr>';
      return;
    }
    const esc = HM_ADMIN.escapeHtml;
    tbody.innerHTML = notifsCache
      .map((n) => {
        const catLabel = n.category === "order" ? "Sipariş / Operasyon" : "Pazarlama";
        const segLabel = SEGMENT_LABELS[n.targetSegment] || n.targetSegment;
        return `
          <tr>
            <td>
              <strong>${esc(n.title)}</strong>
              <div class="muted" style="font-size:12px;">${esc(n.body)}</div>
            </td>
            <td style="font-size:12px;">
              <div><strong>${esc(catLabel)}</strong></div>
              <div class="muted">${esc(segLabel)}</div>
            </td>
            <td style="font-size:12px;">
              <code>${esc(n.targetScreen || "home")}</code>
              ${n.targetId ? `<div class="muted">${esc(n.targetId)}</div>` : ""}
            </td>
            <td style="font-size:12px;">
              <div>Mod: ${n.sendMode === "scheduled" ? "Zamanlanmış" : "Anlık"}</div>
              ${n.scheduledAt ? `<div class="muted">Plan: ${formatDateTime(n.scheduledAt)}</div>` : ""}
              ${n.sentAt ? `<div class="muted">İşlem: ${formatDateTime(n.sentAt)}</div>` : ""}
            </td>
            <td style="font-size:12px;">
              <div>${renderStatusBadge(n)}</div>
              <div class="muted" style="margin-top:4px;">
                Hedef: ${n.eligibleUserCount || 0} • Uygulama İçi: ${n.inAppDeliveredCount || 0} • Uzak Push: ${n.pushDeliveredCount || 0}
              </div>
              ${n.statusNote ? `<div class="muted" style="font-size:11px;margin-top:2px;">${esc(n.statusNote)}</div>` : ""}
            </td>
            <td>
              <button type="button" class="small danger btn-del-notif" data-id="${n.id}">Sil</button>
            </td>
          </tr>
        `;
      })
      .join("");

    tbody.querySelectorAll(".btn-del-notif").forEach((b) =>
      b.addEventListener("click", async () => {
        const id = b.getAttribute("data-id");
        if (!confirm("Bu bildirim kaydını silmek istiyor musunuz?")) return;
        await apiFetch(`/admin/api/notifications/${id}`, { method: "DELETE" });
        await loadNotifs();
      })
    );
  }

  async function loadNotifs() {
    try {
      const res = await apiFetch("/admin/api/notifications");
      notifsCache = Array.isArray(res?.data) ? res.data : [];
      renderPushConfig(res?.pushConfig);
      el("kpiNotifTotal").textContent = String(notifsCache.length);
      el("kpiNotifScheduled").textContent = String(notifsCache.filter((n) => n.status === "scheduled").length);
      el("kpiNotifInApp").textContent = String(
        notifsCache.reduce((sum, n) => sum + Number(n.inAppDeliveredCount || 0), 0)
      );
      el("kpiNotifPush").textContent = String(
        notifsCache.reduce((sum, n) => sum + Number(n.pushDeliveredCount || 0), 0)
      );
      renderTable();
      el("notifsUpdatedAt").textContent = "Son güncelleme: " + new Date().toLocaleTimeString("tr-TR");
    } catch (err) {
      el("pushConfigText").textContent = "Hata: " + err.message;
    }
  }

  el("refreshNotifsBtn").addEventListener("click", loadNotifs);

  el("notifForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const msg = el("notifFormMsg");
    msg.textContent = "İşleniyor...";
    const sendMode = el("notifSendMode").value;
    const schedVal = el("notifScheduledAt").value;
    const payload = {
      title: el("notifTitle").value.trim(),
      body: el("notifBody").value.trim(),
      imageUrl: el("notifImage").value.trim(),
      category: el("notifCategory").value,
      targetSegment: el("notifSegment").value,
      targetScreen: el("notifScreen").value,
      targetId: el("notifTargetId").value.trim(),
      sendMode,
      scheduledAt: sendMode === "scheduled" && schedVal ? new Date(schedVal).toISOString() : "",
    };

    try {
      const res = await apiFetch("/admin/api/notifications", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      msg.textContent = res?.data?.statusNote || "Bildirim kaydedildi.";
      e.target.reset();
      await loadNotifs();
    } catch (err) {
      msg.textContent = "Hata: " + (err.message || "Gönderilemedi");
    }
  });

  loadNotifs();
})();
