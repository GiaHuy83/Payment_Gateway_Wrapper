package console

const consoleHTML = `<!DOCTYPE html>
<html lang="vi">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>Payment Gateway Console</title>
  <style>
    :root {
      --bg: #0b0f19;
      --surface: #121826;
      --surface-2: #1a2235;
      --border: #263149;
      --text: #e6edf7;
      --muted: #8b9bb4;
      --accent: #3b82f6;
      --accent-hover: #2563eb;
      --green: #10b981;
      --amber: #f59e0b;
      --red: #ef4444;
      --purple: #a855f7;
    }
    * { box-sizing: border-box; margin: 0; padding: 0; }
    body {
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Inter, sans-serif;
      background: var(--bg);
      color: var(--text);
      line-height: 1.5;
      min-height: 100vh;
    }
    .hidden { display: none !important; }
    button {
      cursor: pointer;
      border: none;
      border-radius: 8px;
      font-weight: 600;
      font-size: 13px;
      padding: 8px 14px;
      transition: background 0.15s, opacity 0.15s;
    }
    .btn-primary { background: var(--accent); color: #fff; }
    .btn-primary:hover { background: var(--accent-hover); }
    .btn-secondary { background: var(--surface-2); color: var(--text); border: 1px solid var(--border); }
    .btn-secondary:hover { background: #232d45; }
    .btn-danger { background: rgba(239,68,68,0.15); color: #fca5a5; border: 1px solid rgba(239,68,68,0.35); }
    .btn-danger:hover { background: rgba(239,68,68,0.28); }
    .btn-sm { padding: 5px 10px; font-size: 12px; }
    input, select, textarea {
      width: 100%;
      background: #0d1320;
      color: var(--text);
      border: 1px solid var(--border);
      border-radius: 8px;
      padding: 9px 12px;
      font-size: 13px;
      outline: none;
    }
    input:focus, select:focus { border-color: var(--accent); }

    /* Login Gate */
    #login-screen {
      display: flex;
      align-items: center;
      justify-content: center;
      min-height: 100vh;
      padding: 20px;
    }
    .login-card {
      width: 100%;
      max-width: 420px;
      background: var(--surface);
      border: 1px solid var(--border);
      border-radius: 14px;
      padding: 32px;
      box-shadow: 0 20px 50px rgba(0,0,0,0.4);
    }
    .login-card h1 { font-size: 20px; margin-bottom: 6px; }
    .login-card p { color: var(--muted); font-size: 13px; margin-bottom: 20px; }
    .form-group { margin-bottom: 14px; }
    .form-group label { display: block; font-size: 12px; color: var(--muted); margin-bottom: 5px; font-weight: 500; }

    /* Main Shell */
    header {
      background: var(--surface);
      border-bottom: 1px solid var(--border);
      padding: 14px 24px;
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 16px;
      flex-wrap: wrap;
    }
    .brand { display: flex; align-items: center; gap: 10px; font-weight: 700; font-size: 16px; }
    .brand-dot { width: 10px; height: 10px; border-radius: 50%; background: var(--green); box-shadow: 0 0 10px var(--green); }
    .nav-tabs { display: flex; gap: 8px; }
    .nav-tab { background: transparent; color: var(--muted); padding: 8px 14px; border-radius: 8px; }
    .nav-tab.active { background: var(--surface-2); color: var(--text); border: 1px solid var(--border); }
    main { max-width: 1280px; margin: 0 auto; padding: 24px; }

    /* KPI Grid */
    .kpi-grid {
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
      gap: 14px;
      margin-bottom: 22px;
    }
    .kpi-card {
      background: var(--surface);
      border: 1px solid var(--border);
      border-radius: 12px;
      padding: 16px 18px;
    }
    .kpi-label { font-size: 12px; color: var(--muted); margin-bottom: 6px; }
    .kpi-val { font-size: 24px; font-weight: 700; }

    /* Panel & Table */
    .panel {
      background: var(--surface);
      border: 1px solid var(--border);
      border-radius: 12px;
      padding: 18px;
      margin-bottom: 20px;
    }
    .toolbar {
      display: flex;
      gap: 10px;
      flex-wrap: wrap;
      align-items: center;
      justify-content: space-between;
      margin-bottom: 16px;
    }
    .toolbar-left { display: flex; gap: 10px; flex-wrap: wrap; flex: 1; }
    .toolbar-left input { max-width: 280px; }
    .toolbar-left select { max-width: 160px; }

    table { width: 100%; border-collapse: collapse; font-size: 13px; }
    th, td { text-align: left; padding: 11px 12px; border-bottom: 1px solid var(--border); }
    th { color: var(--muted); font-weight: 600; font-size: 12px; text-transform: uppercase; letter-spacing: 0.04em; }
    tr:hover td { background: rgba(255,255,255,0.02); }
    .mono { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12px; }

    .badge {
      display: inline-block;
      padding: 3px 8px;
      border-radius: 999px;
      font-size: 11px;
      font-weight: 700;
    }
    .st-SUCCEEDED { background: rgba(16,185,129,0.16); color: #34d399; }
    .st-PENDING, .st-PROCESSING { background: rgba(245,158,11,0.16); color: #fbbf24; }
    .st-FAILED, .st-EXPIRED { background: rgba(239,68,68,0.16); color: #f87171; }
    .st-REFUNDED { background: rgba(168,85,247,0.16); color: #c084fc; }

    /* Provider Cards */
    .provider-grid {
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(360px, 1fr));
      gap: 18px;
    }
    .provider-card {
      background: var(--surface);
      border: 1px solid var(--border);
      border-radius: 12px;
      padding: 20px;
    }
    .provider-head {
      display: flex;
      align-items: center;
      justify-content: space-between;
      margin-bottom: 12px;
    }
    .provider-title { font-size: 16px; font-weight: 700; text-transform: uppercase; }
    .webhook-box {
      background: #0d1320;
      border: 1px dashed var(--border);
      border-radius: 8px;
      padding: 8px 10px;
      font-size: 11px;
      color: var(--muted);
      margin-bottom: 14px;
      word-break: break-all;
    }
    .toggle-row { display: flex; align-items: center; gap: 8px; font-size: 13px; }
    .toggle-row input[type=checkbox] { width: 16px; height: 16px; }

    /* Modal */
    .modal-backdrop {
      position: fixed;
      inset: 0;
      background: rgba(0,0,0,0.65);
      display: flex;
      align-items: center;
      justify-content: center;
      padding: 20px;
      z-index: 50;
    }
    .modal {
      width: 100%;
      max-width: 640px;
      max-height: 90vh;
      overflow-y: auto;
      background: var(--surface);
      border: 1px solid var(--border);
      border-radius: 14px;
      padding: 22px;
    }
    .modal-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; }
    pre {
      background: #0d1320;
      border: 1px solid var(--border);
      border-radius: 8px;
      padding: 12px;
      overflow-x: auto;
      font-size: 12px;
      color: #cbd5e1;
    }
    .toast {
      position: fixed;
      right: 20px;
      bottom: 20px;
      background: var(--surface-2);
      border: 1px solid var(--border);
      color: var(--text);
      padding: 11px 16px;
      border-radius: 10px;
      font-size: 13px;
      box-shadow: 0 10px 30px rgba(0,0,0,0.4);
      z-index: 100;
    }
  </style>
</head>
<body>

  <!-- Login Screen -->
  <div id="login-screen">
    <div class="login-card">
      <h1>Payment Gateway Console</h1>
      <p>Đăng nhập bằng <code>X-API-Key</code> để quản lý giao dịch và cấu hình Key của PayOS, VNPay, Stripe.</p>
      <div class="form-group">
        <label>API Key (từ biến môi trường API_KEYS)</label>
        <input id="login-key" type="password" placeholder="Nhập API key..." />
      </div>
      <div id="login-err" style="color:#f87171;font-size:12px;margin-bottom:10px;" class="hidden"></div>
      <button class="btn-primary" style="width:100%" onclick="login()">Đăng nhập Console</button>
    </div>
  </div>

  <!-- App Shell -->
  <div id="app-shell" class="hidden">
    <header>
      <div class="brand">
        <span class="brand-dot"></span>
        <span>Payment Gateway Console</span>
        <span id="schema-badge" class="badge st-SUCCEEDED" style="font-weight:600">schema: payments</span>
      </div>
      <div class="nav-tabs">
        <button class="nav-tab active" data-tab="transactions" onclick="switchTab('transactions')">Quản lý Giao dịch</button>
        <button class="nav-tab" data-tab="providers" onclick="switchTab('providers')">Cổng nhập Key PSP</button>
        <button class="nav-tab" data-tab="mcp" onclick="switchTab('mcp')">MCP &amp; Tích hợp</button>
      </div>
      <button class="btn-secondary btn-sm" onclick="logout()">Đăng xuất</button>
    </header>

    <main>
      <!-- TAB 1: Transactions -->
      <section id="tab-transactions">
        <div class="kpi-grid">
          <div class="kpi-card"><div class="kpi-label">Tổng giao dịch</div><div class="kpi-val" id="kpi-total">0</div></div>
          <div class="kpi-card"><div class="kpi-label">Thành công (SUCCEEDED)</div><div class="kpi-val" style="color:var(--green)" id="kpi-ok">0</div></div>
          <div class="kpi-card"><div class="kpi-label">Đang xử lý (PENDING)</div><div class="kpi-val" style="color:var(--amber)" id="kpi-pending">0</div></div>
          <div class="kpi-card"><div class="kpi-label">Thất bại / Hết hạn</div><div class="kpi-val" style="color:var(--red)" id="kpi-fail">0</div></div>
          <div class="kpi-card"><div class="kpi-label">Doanh thu thành công</div><div class="kpi-val" style="font-size:18px" id="kpi-vol">0 VND</div></div>
        </div>

        <div class="panel">
          <div class="toolbar">
            <div class="toolbar-left">
              <input id="tx-search" placeholder="Tìm theo Payment ID, Order ID, Provider Tx..." onkeydown="if(event.key==='Enter') loadTransactions()" />
              <select id="tx-status" onchange="loadTransactions()">
                <option value="">Tất cả trạng thái</option>
                <option value="PENDING">PENDING</option>
                <option value="PROCESSING">PROCESSING</option>
                <option value="SUCCEEDED">SUCCEEDED</option>
                <option value="FAILED">FAILED</option>
                <option value="EXPIRED">EXPIRED</option>
                <option value="REFUNDED">REFUNDED</option>
              </select>
              <select id="tx-provider" onchange="loadTransactions()">
                <option value="">Tất cả cổng PSP</option>
                <option value="payos">PayOS</option>
                <option value="vnpay">VNPay</option>
                <option value="stripe">Stripe</option>
              </select>
              <button class="btn-secondary" onclick="loadTransactions()">Làm mới</button>
            </div>
            <button class="btn-primary" onclick="openCreateModal()">+ Tạo giao dịch mới</button>
          </div>

          <div style="overflow-x:auto">
            <table>
              <thead>
                <tr>
                  <th>Payment ID</th>
                  <th>Order ID</th>
                  <th>Cổng PSP</th>
                  <th>Số tiền</th>
                  <th>Trạng thái</th>
                  <th>Thời gian</th>
                  <th>Thao tác</th>
                </tr>
              </thead>
              <tbody id="tx-tbody">
                <tr><td colspan="7" style="text-align:center;color:var(--muted)">Đang tải...</td></tr>
              </tbody>
            </table>
          </div>
        </div>
      </section>

      <!-- TAB 2: Provider Keys -->
      <section id="tab-providers" class="hidden">
        <div style="margin-bottom:16px;color:var(--muted);font-size:13px;">
          Nhập key của <strong>PayOS</strong>, <strong>VNPay</strong> hoặc <strong>Stripe</strong> ngay tại đây. Hệ thống sẽ lưu vào bảng <code>payments.provider_configs</code> trên Supabase và <strong>hot-reload ngay lập tức</strong> không cần restart Render. Các trường Secret được mask sau khi lưu (để trống nếu muốn giữ nguyên secret cũ).
        </div>
        <div id="provider-grid" class="provider-grid"></div>
      </section>

      <!-- TAB 3: MCP & Integration -->
      <section id="tab-mcp" class="hidden">
        <div class="panel">
          <h3 style="margin-bottom:10px;">Kết nối AI Agent qua Streamable HTTP MCP</h3>
          <p style="color:var(--muted);font-size:13px;margin-bottom:12px;">Dán cấu hình sau vào <code>mcp.json</code> của Cursor / Antigravity / Claude Desktop để AI Agent tự hiểu và gọi API thanh toán:</p>
          <pre id="mcp-snippet"></pre>
        </div>
        <div class="panel">
          <h3 style="margin-bottom:10px;">API Endpoints nhanh</h3>
          <pre id="curl-snippet"></pre>
        </div>
      </section>
    </main>
  </div>

  <!-- Create Payment Modal -->
  <div id="create-modal" class="modal-backdrop hidden">
    <div class="modal">
      <div class="modal-head">
        <h3>Tạo phiên thanh toán mới</h3>
        <button class="btn-secondary btn-sm" onclick="closeModal('create-modal')">Đóng</button>
      </div>
      <div class="form-group">
        <label>Cổng thanh toán (Provider)</label>
        <select id="cp-provider">
          <option value="vnpay">VNPay</option>
          <option value="payos">PayOS</option>
          <option value="stripe">Stripe</option>
        </select>
      </div>
      <div class="form-group">
        <label>Merchant Order ID</label>
        <input id="cp-order" placeholder="ORD-2026-001" />
      </div>
      <div class="form-group">
        <label>Số tiền (Minor units: VND đồng / USD cent)</label>
        <input id="cp-amount" type="number" value="50000" />
      </div>
      <div class="form-group">
        <label>Tiền tệ (3 ký tự ISO)</label>
        <input id="cp-currency" value="VND" />
      </div>
      <div class="form-group">
        <label>Mô tả</label>
        <input id="cp-desc" value="Thanh toan don hang" />
      </div>
      <div class="form-group">
        <label>Return URL</label>
        <input id="cp-return" value="https://example.com/return" />
      </div>
      <div class="form-group">
        <label>Cancel URL</label>
        <input id="cp-cancel" value="https://example.com/cancel" />
      </div>
      <div class="form-group">
        <label>Callback URL (nhận webhook HMAC-SHA256 từ gateway)</label>
        <input id="cp-callback" placeholder="https://your-app.example/webhooks/payment" />
      </div>
      <button class="btn-primary" style="width:100%" onclick="submitCreatePayment()">Tạo Payment</button>
    </div>
  </div>

  <!-- Transaction Detail Modal -->
  <div id="detail-modal" class="modal-backdrop hidden">
    <div class="modal">
      <div class="modal-head">
        <h3>Chi tiết giao dịch</h3>
        <button class="btn-secondary btn-sm" onclick="closeModal('detail-modal')">Đóng</button>
      </div>
      <pre id="detail-json"></pre>
      <h4 style="margin:14px 0 8px;font-size:13px;">Lịch sử Forward Webhook (callback_url)</h4>
      <pre id="detail-deliveries"></pre>
    </div>
  </div>

  <div id="toast" class="toast hidden"></div>

  <script>
    const PROVIDER_META = {
      payos: {
        title: "PayOS (VietQR / Bank Transfer)",
        fields: [
          { key: "base_url", label: "Base URL", secret: false },
          { key: "client_id", label: "Client ID (x-client-id)", secret: false },
          { key: "api_key", label: "API Key (x-api-key)", secret: true },
          { key: "checksum_key", label: "Checksum Key (HMAC-SHA256)", secret: true }
        ]
      },
      vnpay: {
        title: "VNPay (Vietnam Gateway)",
        fields: [
          { key: "payment_url", label: "Payment URL", secret: false },
          { key: "api_url", label: "QueryDR / Refund API URL", secret: false },
          { key: "tmn_code", label: "TMN Code (vnp_TmnCode)", secret: false },
          { key: "hash_secret", label: "Hash Secret (HMAC-SHA512)", secret: true }
        ]
      },
      stripe: {
        title: "Stripe (Global Cards / Checkout)",
        fields: [
          { key: "api_base_url", label: "API Base URL", secret: false },
          { key: "secret_key", label: "Secret Key (sk_test_... / sk_live_...)", secret: true },
          { key: "webhook_secret", label: "Webhook Signing Secret (whsec_...)", secret: true }
        ]
      }
    };

    let apiKey = sessionStorage.getItem("pgw_api_key") || "";
    let overviewData = null;

    function toast(msg) {
      const el = document.getElementById("toast");
      el.textContent = msg;
      el.classList.remove("hidden");
      setTimeout(() => el.classList.add("hidden"), 3200);
    }

    async function apiFetch(url, opts = {}) {
      const headers = Object.assign({ "X-API-Key": apiKey }, opts.headers || {});
      const res = await fetch(url, Object.assign({}, opts, { headers }));
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error?.message || data.error || ("HTTP " + res.status));
      return data;
    }

    async function login() {
      const key = document.getElementById("login-key").value.trim();
      const errEl = document.getElementById("login-err");
      errEl.classList.add("hidden");
      if (!key) { errEl.textContent = "Vui lòng nhập API Key"; errEl.classList.remove("hidden"); return; }
      apiKey = key;
      try {
        await loadOverview();
        sessionStorage.setItem("pgw_api_key", apiKey);
        document.getElementById("login-screen").classList.add("hidden");
        document.getElementById("app-shell").classList.remove("hidden");
        loadTransactions();
        loadProviders();
      } catch (e) {
        apiKey = "";
        errEl.textContent = "Đăng nhập thất bại: " + e.message;
        errEl.classList.remove("hidden");
      }
    }

    function logout() {
      sessionStorage.removeItem("pgw_api_key");
      apiKey = "";
      location.reload();
    }

    function switchTab(name) {
      ["transactions", "providers", "mcp"].forEach(t => {
        document.getElementById("tab-" + t).classList.toggle("hidden", t !== name);
      });
      document.querySelectorAll(".nav-tab").forEach(btn => {
        btn.classList.toggle("active", btn.dataset.tab === name);
      });
      if (name === "transactions") { loadOverview(); loadTransactions(); }
      if (name === "providers") loadProviders();
      if (name === "mcp") renderMCPSnippets();
    }

    async function loadOverview() {
      overviewData = await apiFetch("/console/api/overview");
      document.getElementById("schema-badge").textContent = "schema: " + (overviewData.db_schema || "payments");
      const st = overviewData.stats || {};
      document.getElementById("kpi-total").textContent = st.total_count || 0;
      document.getElementById("kpi-ok").textContent = st.succeeded_count || 0;
      document.getElementById("kpi-pending").textContent = st.pending_count || 0;
      document.getElementById("kpi-fail").textContent = st.failed_count || 0;
      const vols = Object.entries(st.volume_by_currency || {}).map(([c, v]) => Number(v).toLocaleString("vi-VN") + " " + c);
      document.getElementById("kpi-vol").textContent = vols.length ? vols.join(" | ") : "0 VND";
      renderMCPSnippets();
    }

    async function loadTransactions() {
      const qs = new URLSearchParams();
      const s = document.getElementById("tx-search").value.trim();
      const st = document.getElementById("tx-status").value;
      const p = document.getElementById("tx-provider").value;
      if (s) qs.set("search", s);
      if (st) qs.set("status", st);
      if (p) qs.set("provider", p);
      try {
        const data = await apiFetch("/console/api/transactions?" + qs.toString());
        const tbody = document.getElementById("tx-tbody");
        if (!data.items || data.items.length === 0) {
          tbody.innerHTML = '<tr><td colspan="7" style="text-align:center;color:var(--muted);padding:24px;">Chưa có giao dịch nào.</td></tr>';
          return;
        }
        tbody.innerHTML = data.items.map(tx => {
          const dt = new Date(tx.created_at).toLocaleString("vi-VN");
          const canRefund = tx.status === "SUCCEEDED";
          const canSync = tx.status === "PENDING" || tx.status === "PROCESSING";
          return ` + "`" + `<tr>
            <td class="mono">${tx.id}</td>
            <td class="mono">${tx.merchant_order_id}</td>
            <td style="text-transform:uppercase;font-weight:600">${tx.provider}</td>
            <td><strong>${Number(tx.amount).toLocaleString("vi-VN")}</strong> ${tx.currency}</td>
            <td><span class="badge st-${tx.status}">${tx.status}</span></td>
            <td style="color:var(--muted);font-size:12px">${dt}</td>
            <td style="display:flex;gap:6px;flex-wrap:wrap">
              <button class="btn-secondary btn-sm" onclick="inspectTx('${tx.id}')">Chi tiết</button>
              ${canSync ? ` + "`<button class=\"btn-secondary btn-sm\" onclick=\"syncTx('${tx.id}')\">Sync PSP</button>`" + ` : ""}
              ${canRefund ? ` + "`<button class=\"btn-danger btn-sm\" onclick=\"refundTx('${tx.id}')\">Refund</button>`" + ` : ""}
            </td>
          </tr>` + "`" + `;
        }).join("");
      } catch (e) {
        toast("Lỗi tải giao dịch: " + e.message);
      }
    }

    async function inspectTx(id) {
      try {
        const [tx, del] = await Promise.all([
          apiFetch("/api/v1/payments/" + encodeURIComponent(id)),
          apiFetch("/console/api/transactions/" + encodeURIComponent(id) + "/deliveries")
        ]);
        document.getElementById("detail-json").textContent = JSON.stringify(tx, null, 2);
        document.getElementById("detail-deliveries").textContent = JSON.stringify(del.items || [], null, 2);
        document.getElementById("detail-modal").classList.remove("hidden");
      } catch (e) { toast("Lỗi: " + e.message); }
    }

    async function syncTx(id) {
      try {
        const tx = await apiFetch("/api/v1/payments/" + encodeURIComponent(id) + "?sync=true");
        toast("Đã đồng bộ PSP: " + tx.status);
        loadOverview(); loadTransactions();
      } catch (e) { toast("Sync lỗi: " + e.message); }
    }

    async function refundTx(id) {
      if (!confirm("Xác nhận hoàn tiền (Refund) cho giao dịch " + id + "?")) return;
      try {
        await apiFetch("/api/v1/payments/" + encodeURIComponent(id) + "/refund", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ reason: "Admin console refund" })
        });
        toast("Hoàn tiền thành công!");
        loadOverview(); loadTransactions();
      } catch (e) { toast("Refund lỗi: " + e.message); }
    }

    async function loadProviders() {
      try {
        const data = await apiFetch("/console/api/providers");
        const base = data.callback_base_url || location.origin;
        const grid = document.getElementById("provider-grid");
        grid.innerHTML = (data.providers || []).map(p => {
          const meta = PROVIDER_META[p.provider] || { title: p.provider, fields: [] };
          const fieldsHTML = meta.fields.map(f => {
            const val = (p.config && p.config[f.key]) || "";
            return ` + "`" + `<div class="form-group">
              <label>${f.label}</label>
              <input id="prov-${p.provider}-${f.key}" type="${f.secret ? "password" : "text"}" value="${val.replace(/"/g, "&quot;")}" placeholder="${f.secret ? "Nhập secret mới (để trống nếu giữ nguyên)" : ""}" />
            </div>` + "`" + `;
          }).join("");
          return ` + "`" + `<div class="provider-card">
            <div class="provider-head">
              <div class="provider-title">${meta.title}</div>
              <label class="toggle-row">
                <input id="prov-${p.provider}-enabled" type="checkbox" ${p.enabled ? "checked" : ""} />
                <span>${p.enabled ? "Đang bật" : "Đang tắt"}</span>
              </label>
            </div>
            <div class="webhook-box">Webhook / IPN URL: <strong style="color:var(--text)">${base}/api/v1/webhooks/${p.provider}</strong></div>
            ${fieldsHTML}
            <button class="btn-primary" style="width:100%" onclick="saveProvider('${p.provider}')">Lưu &amp; Hot-Reload ${p.provider.toUpperCase()}</button>
          </div>` + "`" + `;
        }).join("");
      } catch (e) { toast("Lỗi tải cấu hình PSP: " + e.message); }
    }

    async function saveProvider(name) {
      const meta = PROVIDER_META[name];
      const enabled = document.getElementById("prov-" + name + "-enabled").checked;
      const cfg = {};
      meta.fields.forEach(f => {
        cfg[f.key] = document.getElementById("prov-" + name + "-" + f.key).value.trim();
      });
      try {
        await apiFetch("/console/api/providers/" + name, {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ enabled, config: cfg })
        });
        toast("Đã lưu & hot-reload " + name.toUpperCase() + " thành công!");
        loadProviders(); loadOverview();
      } catch (e) { toast("Lỗi lưu " + name + ": " + e.message); }
    }

    function openCreateModal() {
      document.getElementById("cp-order").value = "ORD-" + Date.now();
      document.getElementById("create-modal").classList.remove("hidden");
    }
    function closeModal(id) { document.getElementById(id).classList.add("hidden"); }

    async function submitCreatePayment() {
      const payload = {
        provider: document.getElementById("cp-provider").value,
        merchant_order_id: document.getElementById("cp-order").value.trim(),
        amount: parseInt(document.getElementById("cp-amount").value, 10),
        currency: document.getElementById("cp-currency").value.trim().toUpperCase(),
        description: document.getElementById("cp-desc").value.trim(),
        return_url: document.getElementById("cp-return").value.trim(),
        cancel_url: document.getElementById("cp-cancel").value.trim(),
        callback_url: document.getElementById("cp-callback").value.trim()
      };
      try {
        const res = await apiFetch("/api/v1/payments", {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            "Idempotency-Key": "console-" + Date.now() + "-" + Math.random().toString(36).slice(2, 8)
          },
          body: JSON.stringify(payload)
        });
        closeModal("create-modal");
        toast("Tạo giao dịch thành công: " + res.id);
        loadOverview(); loadTransactions();
        inspectTx(res.id);
      } catch (e) { toast("Tạo giao dịch thất bại: " + e.message); }
    }

    function renderMCPSnippets() {
      const base = (overviewData && overviewData.app_url) || location.origin;
      document.getElementById("mcp-snippet").textContent = JSON.stringify({
        mcpServers: {
          "payment-gateway": {
            url: base + "/mcp",
            headers: { "X-API-Key": apiKey || "<YOUR_API_KEY>" }
          }
        }
      }, null, 2);

      document.getElementById("curl-snippet").textContent =
        "curl -X POST " + base + "/api/v1/payments \\\n" +
        "  -H 'Content-Type: application/json' \\\n" +
        "  -H 'X-API-Key: <YOUR_API_KEY>' \\\n" +
        "  -H 'Idempotency-Key: order-001' \\\n" +
        "  -d '{\"provider\":\"vnpay\",\"merchant_order_id\":\"ORD-001\",\"amount\":100000,\"currency\":\"VND\",\"return_url\":\"https://example.com/return\"}'";
    }

    // Auto-login if session key exists
    if (apiKey) {
      document.getElementById("login-key").value = apiKey;
      login();
    }
  </script>
</body>
</html>
`
