# گزارش یکپارچه‌سازی Merchant و دامنه Outlet — سخت‌سازی کسب‌وکار و امنیت

> گزارش تاریخیِ تحویل Outlet است. اعداد آزمون و تصمیم‌های این گزارش مربوط به همان تحویل‌اند. برای معماری و مالکیت فعلی مشارکت، [راهنمای جاری](README.md) را ببینید.

## خلاصه اجرایی

سخت‌سازی Merchant Integration روی کد فعلی انجام شد: ایزولاسیون بین Outlet در عملیات Partner، جداسازی وضعیت تجاری Merchant از وضعیت حساب BNPL، admission authoritative برای origination (Partner Create، Confirm، Decision Create)، رفع race پذیرش قبل از Tx، validation سخت‌گیرانه Reference، fencing نسخه aggregate، FK مالکیت ترکیبی در schema، replay Provision بدون وابستگی به Merchant زنده، مسیر/مجوز Terminal مفرد، فیلد `outlet_id` در Partner API، و تنظیم topicهای consumer.

`make test-all` موفق بود (unit 2658، integration 2829). `verify_contract.py` و `graphify update .` اجرا شدند. Bugbot دو یافته را گزارش کرد که هر دو در همین بسته اصلاح شدند.

ریسک باقی‌مانده اصلی TOCTOU بین‌سرویسی است (Reference قبل از commit محلی) و وابستگی خارجی به Gateway Workspace Resolver.

## یافته‌ها و اصلاحات

### ۱. دسترسی متقاطع Outlet (بحرانی)

- **علت:** عملیات Partner فقط با `ExternalMerchantID` مالکیت را چک می‌کردند.
- **فایل‌ها:** `get_partner_status.go`, `cancel.go`, `partner_select_credit_kind.go`, `verify_by_merchant.go`, REST handlers، `CheckoutSession.OwnedByOutlet`.
- **اصلاح:** `MerchantOutletID` از Principal اجباری است؛ mismatch → opaque not-found. Preflight SelectCreditKind نیز outlet را قبل از CRS چک می‌کند.
- **Invariant:** Credential متعلق به Outlet A هرگز Checkout/Return Destination متعلق به Outlet B را نمی‌بیند یا تغییر نمی‌دهد.
- **تست‌ها:** `partner_outlet_ownership_test.go`.

### ۲. وضعیت تجاری در برابر وضعیت حساب BNPL (بحرانی)

- **علت:** Lifecycle با `mapMerchantStatus` فیلد `MerchantProfile.Status` را بازنویسی می‌کرد.
- **فایل‌ها:** `merchant_profile.go` (`CommercialStatus`)، `ApplyReferenceProjection`، `merchantreferenceuc/process.go`، schema `commercial_status`.
- **اصلاح:** Projection فقط `display_name`، `commercial_status`، `aggregate_version` را به‌روز می‌کند؛ Status حساب BNPL دست‌نخورده می‌ماند.
- **Invariant:** رویداد ACTIVE نمی‌تواند حساب تعلیق‌شده BNPL را فعال کند.
- **تست‌ها:** `merchantreferenceuc/process_test.go`.

### ۳. Admission و race (بحرانی)

- **Partner Create:** اگر peek قدیمی replay ببیند ولی Tx باید create کند → sentinel، admit خارج Tx، یک retry.
- **Decision Create / Confirm:** `AdmitNewCheckout` خارج Tx؛ خطای transport → `ExternalServiceUnavailable`.
- **Terminal Provision:** replay دقیق بدون Reference؛ create جدید نیازمند `terminal_setup_allowed`.
- **تست‌ها:** `admission_race_test.go`، `decisionuc/admission_test.go`، `provision_admission_test.go`.

### ۴. Reference validation

- Outlet غیر ACTIVE با predicateهای allow رد می‌شود.
- نسخه‌ها، presence تکراری، participation صفر، order-preparation-only همچنان fail-closed.

### ۵. یکپارچگی DB

- UNIQUE ترکیبی outlet و FK ترکیبی برای terminals، return destinations، checkout_sessions، contracts، installments، allocations.
- Baseline + `assets/db/init` + privilege SHA هم‌تراز.

### ۶. پنل و API

- مسیر مفرد `.../terminal`؛ GET با `bnpl:merchantterminals:read:merchant`؛ manage برای mutate.
- SELECTED_OUTLETS برای عملیات outlet-scoped کافی است.
- Partner Create: JSON `outlet_id` (نه `external_outlet_id`).
- پاسخ outlet پنل: `outlet_id`، display_name، status، presences، offer_preparation_mode.

### ۷. Config

- Consumer topics در `.env.example`، `.env.dev.hamravesh.example`، `deploy/bnpl/hamravesh/compose.yaml` به topicهای نهایی پر شدند.
- Envoy: پیشوند `/api/v1/merchant` کافی است؛ تغییر جدا برای terminal لازم نبود.

## اینورینت‌های کسب‌وکار

| اینورینت | تضمین |
|---|---|
| ایزولاسیون Outlet | Principal outlet + OwnedByOutlet در Core و preflight |
| مالکیت Merchant/Outlet | FK ترکیبی DB + قفل Tx |
| وضعیت مستقل lifecycle | commercial_status جدا از Status BNPL |
| Admission | Reference فعلی؛ peek قدیمی کافی نیست |
| نسخه monotonic | `aggregate_version < EXCLUDED` در SQL |
| Idempotency | replay بدون admission؛ key conflict حفظ |
| تعهد مالی موجود | repayment/FC/reconcile/cancel امن بدون admission فروش |
| Terminal/Credential | replay TTL؛ revoke دائمی؛ یک terminal per outlet |

## ماتریس Gateway (نیازهای BNPL)

| Method | Path | Permission | Workspace | Outlet scope |
|---|---|---|---|---|
| GET | `/api/v1/merchant` | `bnpl:merchantprofile:read:merchant` | بله | ALL برای تنظیمات merchant-wide |
| GET | `/api/v1/merchant/outlets` | `bnpl:outlets:read:merchant` | بله | فیلتر قبل از pagination |
| GET | `/api/v1/merchant/sales` | `bnpl:contracts:read:merchant` | بله | فیلتر scope |
| GET | `/api/v1/merchant/outlets/{external_outlet_id}/terminal` | `bnpl:merchantterminals:read:merchant` | بله | outlet در ALL یا SELECTED |
| POST | همان | `bnpl:merchantterminals:manage:merchant` | بله | همان |
| POST | `.../terminal/credentials/rotate` | manage | بله | همان |
| POST | `.../terminal/credentials/{id}/retire` | manage | بله | همان |

Partner Terminal API: احراز هویت Terminal/API-Key؛ workspace Identity لازم نیست. Resolver خارجی Gateway همچنان خارج از محدوده است.

## نتایج اعتبارسنجی

| چک | نتیجه |
|---|---|
| Unit (`make test`) | PASS — 2658 |
| Integration | PASS — 2829 |
| `make test-all` | PASS |
| `make swagger` | اجرا شد |
| `verify_contract.py` | اجرا شد |
| `graphify update .` | به‌روز شد |
| Bugbot | ۲ یافته → اصلاح شد |
| gofmt (مسیرهای تغییر اصلی) | اجرا شد |

## ریسک‌ها و مسدودکننده‌ها

1. **TOCTOU بین‌سرویسی:** Admission قبل از commit؛ Merchant ممکن است بلافاصله بعد revoke کند — atomic بین سرویس‌ها ممکن نیست.
2. **Gateway Workspace Resolver:** خارجی؛ بدون آن پنل fail-closed می‌ماند.
3. **Idempotent Replay Participation با Merchant:** ambiguity قراردادی قبلی باقی است؛ با owner_version بالاتر به‌تنهایی پذیرش گزارش فرض نمی‌شود.
4. **همگام‌سازی اولیه Outlet:** lifecycle + ListOutlets؛ وابستگی به در دسترس بودن Merchant Service.
5. **Decision purchase_context:** همچنان `external_outlet_id` در API مشتری (متفاوت از Partner `outlet_id`) — قرارداد عمومی Decision تغییر نکرد.

## خلاصه تغییرات (گروه‌بندی)

- **Auth Partner / Ownership:** checkoutsessionuc + checkoutsessionrs + model
- **Admission:** admission.go (Partner/Confirm)، decisionuc/admission، merchant/admission.go، provision.go
- **Commercial status:** model، merchantprofilerp، merchantreferenceuc، schema
- **Reference:** reference_serdser(+test)
- **DB:** 000_schema (migrations + assets)، privilege/settler SHA، ownership integration test
- **Panel/API:** merchantterminalrs، permission catalog، merchantrs outlet_id
- **Config:** .env.example، .env.dev.hamravesh.example، compose.yaml
- **Docs/Swagger:** gen/swagger (از make swagger)، این گزارش
- **بدون تغییر:** Alloy، Loki، Tempo، Grafana، OTLP، Promtail

بدون migration جدا و بدون لایه سازگاری/alias منسوخ.

## پیشنهاد پیام‌های commit (کمتر از ۷۲ کاراکتر)

```text
fix(merchant): enforce outlet-scoped partner authorization
fix(merchant): separate commercial_status from BNPL account status
fix(checkout): harden admission races for partner and decision create
fix(terminal): replay without live reference; require admit on create
fix(db): add composite ownership FKs for outlet-scoped tables
```
