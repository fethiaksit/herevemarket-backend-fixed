requireAuth();

const ORDERS_API_URL = "/admin/api/orders";
const AUTO_REFRESH_MS = 12000;
const MOBILE_MEDIA_QUERY = "(max-width: 767px)";
const STATUS_VALUES = [
  "pending",
  "confirmed",
  "preparing",
  "ready",
  "assigned",
  "out_for_delivery",
  "delivered",
  "delivery_failed",
  "cancelled",
];

const STATUS_LABELS = {
  pending: "Sipariş Alındı",
  confirmed: "Sipariş Onaylandı",
  approved: "Sipariş Onaylandı",
  preparing: "Hazırlanıyor",
  processing: "Hazırlanıyor",
  ready: "Teslimata Hazır",
  assigned: "Kurye Atandı",
  out_for_delivery: "Yola Çıktı",
  shipped: "Yola Çıktı",
  delivered: "Teslim Edildi",
  delivery_failed: "Teslim Edilemedi",
  cancelled: "İptal Edildi",
};

let activeCouriersCache = [];

async function fetchActiveCouriersForAssignment() {
  try {
    const res = await fetch("/admin/api/couriers", { headers: authHeaders() });
    if (!res.ok) return [];
    const payload = await safeJson(res);
    activeCouriersCache = (Array.isArray(payload?.data) ? payload.data : []).filter((c) => c.isActive);
    return activeCouriersCache;
  } catch {
    return [];
  }
}

const PAYMENT_LABELS = {
  cash: "Nakit",
  card: "Kart",
};

const state = {
  page: 1,
  limit: 20,
  totalPages: 1,
  filters: { status: "", paymentMethod: "", search: "" },
  loading: false,
  statusSaving: false,
  detailOpen: false,
  autoRefreshTimer: null,
  isMobile: window.matchMedia(MOBILE_MEDIA_QUERY).matches,
};

function debounce(fn, wait) {
  let timer = null;
  return (...args) => {
    window.clearTimeout(timer);
    timer = window.setTimeout(() => fn(...args), wait);
  };
}

function getStatusLabel(status) {
  return STATUS_LABELS[(status || "").toLowerCase()] || "-";
}

function getPaymentLabel(method) {
  return PAYMENT_LABELS[(method || "").toLowerCase()] || "-";
}

function formatDateTime(value) {
  const date = value ? new Date(value) : null;
  if (!date || Number.isNaN(date.getTime())) return "-";
  return date.toLocaleString("tr-TR");
}

function formatCurrency(value) {
  if (typeof value !== "number") return "-";
  return value.toLocaleString("tr-TR", { style: "currency", currency: "TRY", maximumFractionDigits: 2 });
}

function statusClass(status) {
  const key = (status || "").toLowerCase();
  if (key === "delivered") return "hm-badge hm-badge-success";
  if (key === "cancelled" || key === "delivery_failed") return "hm-badge hm-badge-error";
  if (key === "assigned" || key === "out_for_delivery" || key === "shipped") return "hm-badge hm-badge-info";
  return "hm-badge hm-badge-warning";
}

function currentQuery() {
  const params = new URLSearchParams();
  params.set("page", String(state.page));
  params.set("limit", String(state.limit));
  if (state.filters.status) params.set("status", state.filters.status);
  if (state.filters.paymentMethod) params.set("paymentMethod", state.filters.paymentMethod);
  if (state.filters.search) params.set("search", state.filters.search);
  return params.toString();
}

function updateLastRefreshed() {
  setText("ordersLastUpdated", `Son güncelleme: ${new Date().toLocaleTimeString("tr-TR")}`);
}

function itemQuantityTotal(items) {
  if (!Array.isArray(items)) return 0;
  return items.reduce((sum, item) => sum + (Number(item && item.quantity) || 0), 0);
}

function renderEmpty(message) {
  const tbody = document.getElementById("ordersTableBody");
  const cardList = document.getElementById("ordersCardList");
  if (tbody) {
    tbody.innerHTML = "";
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.colSpan = 8;
    cell.className = "muted";
    cell.textContent = message;
    row.appendChild(cell);
    tbody.appendChild(row);
  }
  if (cardList) cardList.innerHTML = `<p class="muted">${message}</p>`;
}

function orderActions(orderId, currentStatus) {
  const wrap = document.createElement("div");
  wrap.className = "hm-action-group";

  const detailButton = document.createElement("button");
  detailButton.type = "button";
  detailButton.className = "small ghost";
  detailButton.textContent = "Detay";
  detailButton.addEventListener("click", () => openDetailById(orderId));

  const statusSelect = document.createElement("select");
  statusSelect.className = "table-input";
  STATUS_VALUES.forEach((status) => {
    const option = document.createElement("option");
    option.value = status;
    option.textContent = getStatusLabel(status);
    option.selected = status === (currentStatus || "").toLowerCase();
    statusSelect.appendChild(option);
  });

  const saveStatusButton = document.createElement("button");
  saveStatusButton.type = "button";
  saveStatusButton.className = "small";
  saveStatusButton.textContent = "Durum Değiştir";
  saveStatusButton.addEventListener("click", () => updateOrderStatus(orderId, statusSelect.value));

  const deleteButton = document.createElement("button");
  deleteButton.type = "button";
  deleteButton.className = "small danger";
  deleteButton.textContent = "Sil";
  deleteButton.addEventListener("click", () => deleteOrder(orderId));

  wrap.append(detailButton, statusSelect, saveStatusButton, deleteButton);
  return wrap;
}

function hasCoordinates(address) {
  if (!address || typeof address !== "object") return false;
  const lat = Number(address.latitude);
  const lon = Number(address.longitude);
  return Number.isFinite(lat) && Number.isFinite(lon) && (lat !== 0 || lon !== 0);
}

function formatAddressCompact(address) {
  if (!address || typeof address !== "object") return "";
  const parts = [address.neighborhood, address.district, address.city].filter(Boolean);
  if (parts.length > 0) return parts.join(", ");
  return address.title || "";
}

function renderTable(orders) {
  const tbody = document.getElementById("ordersTableBody");
  if (!tbody) return;
  tbody.innerHTML = "";

  orders.forEach((order) => {
    const row = document.createElement("tr");
    const orderId = getId(order);
    row.dataset.orderId = orderId || "";

    const esc = window.HM_ADMIN ? HM_ADMIN.escapeHtml : (s) => String(s ?? "");
    const locSummary = formatAddressCompact(order.address);
    const gpsPill = hasCoordinates(order.address)
      ? ' <span class="hm-badge hm-badge-info" style="font-size:10px;padding:2px 6px;">GPS</span>'
      : "";

    const dateCell = document.createElement("td");
    dateCell.textContent = formatDateTime(order.createdAt);
    row.appendChild(dateCell);

    const codeCell = document.createElement("td");
    codeCell.innerHTML = `<strong>${esc(order.orderCode || "-")}</strong>`;
    row.appendChild(codeCell);

    const phoneCell = document.createElement("td");
    phoneCell.innerHTML = `<div>${esc(order.userPhone || "-")}</div>${
      locSummary || gpsPill
        ? `<div class="muted" style="font-size:12px;">${esc(locSummary)}${gpsPill}</div>`
        : ""
    }`;
    row.appendChild(phoneCell);

    const totalCell = document.createElement("td");
    totalCell.innerHTML = `<strong>${esc(formatCurrency(order.totalPrice))}</strong>`;
    row.appendChild(totalCell);

    const paymentCell = document.createElement("td");
    paymentCell.textContent = getPaymentLabel(order.paymentMethod);
    row.appendChild(paymentCell);

    const statusCell = document.createElement("td");
    const statusBadge = document.createElement("span");
    statusBadge.className = statusClass(order.status);
    statusBadge.textContent = getStatusLabel(order.status);
    statusCell.appendChild(statusBadge);
    row.appendChild(statusCell);

    const qtyCell = document.createElement("td");
    qtyCell.textContent = String(itemQuantityTotal(order.items));
    row.appendChild(qtyCell);

    const actionCell = document.createElement("td");
    actionCell.appendChild(orderActions(orderId, order.status));
    row.appendChild(actionCell);

    tbody.appendChild(row);
  });
}

function renderCards(orders) {
  const cardList = document.getElementById("ordersCardList");
  if (!cardList) return;
  cardList.innerHTML = "";

  orders.forEach((order) => {
    const orderId = getId(order);
    const card = document.createElement("article");
    card.className = "hm-order-card";
    card.dataset.orderId = orderId || "";

    const header = document.createElement("h4");
    header.innerHTML = `<span>${order.orderCode || "-"}</span><span class="${statusClass(order.status)}">${getStatusLabel(order.status)}</span>`;

    const details = document.createElement("div");
    details.innerHTML = `
      <p><strong>Tarih:</strong> ${formatDateTime(order.createdAt)}</p>
      <p><strong>Telefon:</strong> ${order.userPhone || "-"}</p>
      <p><strong>Toplam:</strong> ${formatCurrency(order.totalPrice)}</p>
      <p><strong>Ödeme:</strong> ${getPaymentLabel(order.paymentMethod)}</p>
      <p><strong>Ürün Adedi:</strong> ${itemQuantityTotal(order.items)}</p>
    `;

    card.append(header, details, orderActions(orderId, order.status));
    cardList.appendChild(card);
  });
}

function renderOrders(orders) {
  if (!Array.isArray(orders) || orders.length === 0) {
    renderEmpty("Henüz sipariş yok.");
    return;
  }

  renderTable(orders);
  renderCards(orders);
}

async function openDetail(order) {
  const dialog = document.getElementById("orderDetailDialog");
  const content = document.getElementById("orderDetailContent");
  if (!dialog || !content) return;

  const esc = window.HM_ADMIN ? HM_ADMIN.escapeHtml : (s) => String(s ?? "");
  const orderId = getId(order);
  const items = Array.isArray(order.items) ? order.items : [];
  const address = order.address && typeof order.address === "object" ? order.address : null;
  const history = Array.isArray(order.statusHistory) ? order.statusHistory : [];
  const itemRows = items
    .map((item) => {
      const subtotal = (Number(item.price) || 0) * (Number(item.quantity) || 0);
      return `<li>${esc(item.name || "-")} x${item.quantity || 0} – ${formatCurrency(subtotal)}</li>`;
    })
    .join("");

  const couriers = await fetchActiveCouriersForAssignment();
  const courierOptions = couriers
    .map(
      (c) =>
        `<option value="${c.id}" ${order.courierId === c.id ? "selected" : ""}>${esc(c.name)} (${esc(c.vehicleType)} ${c.isOnline && c.isAvailable ? "• Müsait" : c.isOnline ? "• Çevrimiçi" : "• Çevrimdışı"})</option>`
    )
    .join("");

  const canAssign = !["delivered", "cancelled", "pending"].includes((order.status || "").toLowerCase());
  const assignBlock = canAssign
    ? `
      <div class="hm-order-address" style="margin-top:12px;">
        <h4>Kurye Atama / Değiştirme</h4>
        <p><strong>Mevcut Kurye:</strong> ${esc(order.courierName || "Atanmadı")}</p>
        <div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center;margin-top:8px;">
          <select id="detailCourierSelect" style="flex:1;min-width:200px;">
            <option value="">Kurye seçin...</option>
            ${courierOptions}
          </select>
          <button type="button" id="detailAssignCourierBtn" class="small">
            ${order.courierId ? "Kuryeyi Değiştir" : "Kurye Ata"}
          </button>
        </div>
      </div>
    `
    : `<p><strong>Kurye:</strong> ${esc(order.courierName || "Atanmadı")}</p>`;

  const failedRestockBlock =
    (order.status || "").toLowerCase() === "delivery_failed"
      ? `
        <div class="hm-order-address" style="border-color:var(--hm-error-border);">
          <h4>Teslim Edilemedi — Mağaza İade İşlemi</h4>
          <p><strong>Sebep:</strong> ${esc(order.failureReason || "-")} ${order.failureNote ? "— " + esc(order.failureNote) : ""}</p>
          <button type="button" id="detailReturnRestockBtn" class="small danger" style="margin-top:6px;">Ürünleri Mağazaya İade Al &amp; Stoğu Geri Yükle</button>
        </div>
      `
      : "";

  const overrideBlock =
    ["assigned", "out_for_delivery", "shipped"].includes((order.status || "").toLowerCase())
      ? `
        <div class="hm-order-address">
          <h4>Teslimat Kodu Yönetici İstisnası (Audit Kayıtlı)</h4>
          <div style="display:flex;gap:8px;flex-wrap:wrap;margin-top:6px;">
            <input type="text" id="detailOverrideReason" placeholder="Gerekçe (en az 5 karakter)" style="flex:1;min-width:200px;" />
            <button type="button" id="detailOverrideBtn" class="small ghost">Gerekçeli Teslim Onayla</button>
          </div>
        </div>
      `
      : "";

  const historyRows = history.length
    ? history
        .map(
          (h) =>
            `<li style="margin-bottom:4px;"><strong>${esc(getStatusLabel(h.toStatus))}</strong> <span class="muted">(${esc(h.actorRole || "-")}, ${formatDateTime(h.timestamp)})</span>${h.note ? ` — ${esc(h.note)}` : ""}</li>`
        )
        .join("")
    : '<li class="muted">Durum geçmişi kaydı yok.</li>';

  content.innerHTML = `
    <p><strong>Sipariş Kodu:</strong> #${esc(order.orderCode || "-")}</p>
    <p><strong>Tarih:</strong> ${formatDateTime(order.createdAt)}</p>
    <p><strong>Telefon:</strong> ${esc(order.userPhone || "-")}</p>
    <p><strong>Ödeme:</strong> ${getPaymentLabel(order.paymentMethod)} • <strong>Durum:</strong> <span class="${statusClass(order.status)}">${getStatusLabel(order.status)}</span></p>
    ${renderAddressDetail(address)}
    ${assignBlock}
    ${failedRestockBlock}
    ${overrideBlock}
    <h4>Ürünler:</h4>
    <ul>${itemRows || "<li>Ürün bulunmuyor.</li>"}</ul>
    <p><strong>Toplam:</strong> ${formatCurrency(order.totalPrice)}</p>
    <h4>Durum Geçmişi:</h4>
    <ul>${historyRows}</ul>
  `;

  document.getElementById("detailAssignCourierBtn")?.addEventListener("click", async () => {
    const cid = document.getElementById("detailCourierSelect")?.value || "";
    if (!cid) {
      if (typeof showToast === "function") showToast("Lütfen bir kurye seçin.", "warning");
      return;
    }
    const endpoint = order.courierId
      ? `${ORDERS_API_URL}/${orderId}/reassign-courier`
      : `${ORDERS_API_URL}/${orderId}/assign-courier`;
    const res = await fetch(endpoint, {
      method: "POST",
      headers: authHeaders(),
      body: JSON.stringify({ courierId: cid }),
    });
    if (handleUnauthorized(res)) return;
    const p = await safeJson(res);
    if (!res.ok) {
      if (typeof showToast === "function") showToast((p && (p.message || p.error)) || "Kurye atanamadı.", "error");
      return;
    }
    if (typeof showToast === "function") showToast(p.message || "Kurye atandı.", "success");
    await fetchOrders(true);
    openDetail(p.data || order);
  });

  document.getElementById("detailReturnRestockBtn")?.addEventListener("click", async () => {
    if (!window.confirm("Ürünleri mağazaya iade alıp stoğu geri yüklemek istiyor musunuz?")) return;
    const res = await fetch(`${ORDERS_API_URL}/${orderId}/return-restock`, {
      method: "POST",
      headers: authHeaders(),
    });
    if (handleUnauthorized(res)) return;
    const p = await safeJson(res);
    if (!res.ok) {
      if (typeof showToast === "function") showToast((p && p.message) || "İşlem başarısız.", "error");
      return;
    }
    if (typeof showToast === "function") showToast("Stok başarıyla iade edildi.", "success");
    closeDetail();
    await fetchOrders(true);
  });

  document.getElementById("detailOverrideBtn")?.addEventListener("click", async () => {
    const reason = (document.getElementById("detailOverrideReason")?.value || "").trim();
    if (reason.length < 5) {
      if (typeof showToast === "function") showToast("En az 5 karakterlik gerekçe yazın.", "warning");
      return;
    }
    const res = await fetch(`${ORDERS_API_URL}/${orderId}/delivery-code/override`, {
      method: "POST",
      headers: authHeaders(),
      body: JSON.stringify({ reason }),
    });
    if (handleUnauthorized(res)) return;
    const p = await safeJson(res);
    if (!res.ok) {
      if (typeof showToast === "function") showToast((p && p.message) || "İstisna uygulanamadı.", "error");
      return;
    }
    if (typeof showToast === "function") showToast("Teslimat gerekçeli istisna ile tamamlandı.", "success");
    closeDetail();
    await fetchOrders(true);
  });

  state.detailOpen = true;
  if (!dialog.open) dialog.showModal();
}

function renderAddressDetail(address) {
  if (!address) {
    return '<p><strong>Adres:</strong> —</p>';
  }

  const esc = window.HM_ADMIN ? HM_ADMIN.escapeHtml : (s) => String(s ?? "");
  const title = esc(address.title || "-");
  const fullText = esc(address.fullText || "-");
  const note = esc(address.note || "-");

  const structuredParts = [address.city, address.district, address.neighborhood].filter(Boolean);
  const structuredLine = structuredParts.length
    ? `<p><strong>İl / İlçe / Mahalle:</strong> ${esc(structuredParts.join(" / "))}</p>`
    : "";

  let coordsLine = `<p class="muted"><strong>GPS Koordinatı:</strong> Belirtilmedi (manuel / eski adres)</p>`;
  if (hasCoordinates(address)) {
    const lat = Number(address.latitude).toFixed(6);
    const lon = Number(address.longitude).toFixed(6);
    const osmUrl = `https://www.openstreetmap.org/?mlat=${lat}&mlon=${lon}#map=17/${lat}/${lon}`;
    coordsLine = `
      <div style="display:flex;flex-wrap:wrap;align-items:center;gap:10px;margin-top:8px;">
        <span class="hm-badge hm-badge-info">GPS: ${lat}, ${lon}</span>
        <a href="${osmUrl}" target="_blank" rel="noopener noreferrer" class="hm-btn hm-btn-sm hm-btn-ghost">
          OpenStreetMap'te Konumu Aç ↗
        </a>
      </div>
    `;
  }

  return `
    <div class="hm-order-address">
      <h4>Teslimat Adresi &amp; Konum</h4>
      <p><strong>Adres Başlığı:</strong> ${title}</p>
      ${structuredLine}
      <p class="hm-order-address-text"><strong>Açık Adres:</strong> ${fullText}</p>
      <p><strong>Adres Notu:</strong> ${note}</p>
      ${coordsLine}
    </div>
  `;
}

async function openDetailById(orderId) {
  if (!orderId) return;
  const res = await fetch(`${ORDERS_API_URL}/${orderId}`, { headers: authHeaders() });
  if (handleUnauthorized(res)) return;
  const payload = await safeJson(res);
  if (!res.ok) {
    setText("ordersStatus", "Siparişler alınamadı. Lütfen tekrar deneyin.");
    return;
  }
  openDetail(payload?.data || payload);
}

function closeDetail() {
  const dialog = document.getElementById("orderDetailDialog");
  if (dialog?.open) dialog.close();
  state.detailOpen = false;
}

async function fetchOrders(manual = false) {
  if (state.loading) return;
  if (!manual && (state.detailOpen || state.statusSaving)) return;

  state.loading = true;
  if (manual) setText("ordersStatus", "Siparişler yükleniyor...");

  const res = await fetch(`${ORDERS_API_URL}?${currentQuery()}`, { headers: authHeaders() });
  state.loading = false;

  if (handleUnauthorized(res)) return;

  const payload = await safeJson(res);
  if (!res.ok) {
    setText("ordersStatus", "Siparişler alınamadı. Lütfen tekrar deneyin.");
    renderEmpty("Siparişler alınamadı. Lütfen tekrar deneyin.");
    return;
  }

  const data = Array.isArray(payload?.data) ? payload.data : [];
  const pagination = payload?.pagination || {};
  state.totalPages = Number(pagination.totalPages) || 1;

  setText("ordersPaginationInfo", `Toplam kayıt: ${pagination.total || 0} • Toplam sayfa: ${state.totalPages}`);
  setText("currentPageText", `Sayfa ${state.page}`);
  setText("ordersStatus", "");

  const prevButton = document.getElementById("prevPageButton");
  const nextButton = document.getElementById("nextPageButton");
  if (prevButton) prevButton.disabled = state.page <= 1;
  if (nextButton) nextButton.disabled = state.page >= state.totalPages;

  renderOrders(data);
  updateLastRefreshed();
}

async function updateOrderStatus(orderId, status) {
  if (!orderId) return;
  state.statusSaving = true;
  setText("ordersStatus", "Durum değiştiriliyor...");

  const res = await fetch(`${ORDERS_API_URL}/${orderId}/status`, {
    method: "PUT",
    headers: authHeaders(),
    body: JSON.stringify({ status }),
  });

  state.statusSaving = false;
  if (handleUnauthorized(res)) return;

  if (!res.ok) {
    setText("ordersStatus", "Siparişler alınamadı. Lütfen tekrar deneyin.");
    return;
  }

  setText("ordersStatus", "Durum güncellendi.");
  if (typeof showToast === "function") showToast("Sipariş durumu güncellendi.", "success");
  await fetchOrders(true);
}

async function deleteOrder(orderId) {
  if (!orderId) return;
  if (!window.confirm("Sipariş silinsin mi?")) return;

  const res = await fetch(`${ORDERS_API_URL}/${orderId}`, {
    method: "DELETE",
    headers: authHeaders(),
  });

  if (handleUnauthorized(res)) return;
  if (!res.ok) {
    setText("ordersStatus", "Siparişler alınamadı. Lütfen tekrar deneyin.");
    if (typeof showToast === "function") showToast("Sipariş silinemedi.", "error");
    return;
  }

  if (typeof showToast === "function") showToast("Sipariş silindi.", "info");
  await fetchOrders(true);
}

function readFiltersFromUI() {
  state.filters.status = document.getElementById("statusFilter")?.value || "";
  state.filters.paymentMethod = document.getElementById("paymentFilter")?.value || "";
  state.filters.search = (document.getElementById("searchFilter")?.value || "").trim();
  state.limit = Number(document.getElementById("limitFilter")?.value || "20") || 20;
}

function clearFilters() {
  document.getElementById("statusFilter").value = "";
  document.getElementById("paymentFilter").value = "";
  document.getElementById("searchFilter").value = "";
  document.getElementById("limitFilter").value = "20";
  readFiltersFromUI();
  state.page = 1;
  fetchOrders(true);
}

function startAutoRefresh() {
  stopAutoRefresh();
  state.autoRefreshTimer = window.setInterval(() => fetchOrders(false), AUTO_REFRESH_MS);
}

function stopAutoRefresh() {
  if (!state.autoRefreshTimer) return;
  window.clearInterval(state.autoRefreshTimer);
  state.autoRefreshTimer = null;
}

const onResize = debounce(() => {
  const nextMode = window.matchMedia(MOBILE_MEDIA_QUERY).matches;
  if (nextMode !== state.isMobile) {
    state.isMobile = nextMode;
    fetchOrders(true);
  }
}, 150);

function bindEvents() {
  document.getElementById("applyFiltersButton")?.addEventListener("click", () => {
    readFiltersFromUI();
    state.page = 1;
    fetchOrders(true);
  });

  document.getElementById("clearFiltersButton")?.addEventListener("click", clearFilters);
  document.getElementById("refreshOrdersButton")?.addEventListener("click", () => fetchOrders(true));

  document.getElementById("prevPageButton")?.addEventListener("click", () => {
    if (state.page <= 1) return;
    state.page -= 1;
    fetchOrders(true);
  });

  document.getElementById("nextPageButton")?.addEventListener("click", () => {
    if (state.page >= state.totalPages) return;
    state.page += 1;
    fetchOrders(true);
  });

  document.getElementById("closeDetailButton")?.addEventListener("click", closeDetail);
  document.getElementById("orderDetailDialog")?.addEventListener("close", () => {
    state.detailOpen = false;
  });

  window.addEventListener("resize", onResize);
  window.addEventListener("beforeunload", () => {
    stopAutoRefresh();
    window.removeEventListener("resize", onResize);
  });
}

document.addEventListener("DOMContentLoaded", () => {
  bindEvents();
  readFiltersFromUI();
  fetchOrders(true);
  startAutoRefresh();
});
