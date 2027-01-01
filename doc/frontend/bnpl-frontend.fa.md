# راهنمای اتصال Frontendهای BNPL به Backend (فارسی)

> **مخاطب:** تیم‌های Frontend مشتری، پنل Merchant، Hosted Checkout و QA خود BNPL.  
> **زبان:** فارسی · [English](bnpl-frontend.en.md)  
> **به‌روزرسانی قرارداد (۷ دسامبر ۲۰۲۶):** فاز ۵ — Partner Checkout Session برای **online و POS**؛ انتخاب مشتری با `PUT .../selection` و OTP؛ حذف `POST /checkout-decisions`. changelog شناسه‌های خارجی: [changelog](bnpl-frontend-external-ids-changelog.fa.md).
> **پیشوند API:** `/api/v1`؛ نام سرویس نباید به مسیر اضافه شود.  
> **مستند Merchant Backend:** [فارسی](../integration/partner-checkout.md) / [English](../integration/partner-checkout.en.md).  
> **معماری:** [Checkout فاز ۵](../architecture/checkout-architecture.fa.md). لینک پرداخت فاز ۶ مسیر جداگانهٔ مشتری با ورود عادی است (بخش ۱۰)؛ پذیرش مشترک هنوز باز است.

هدف این مستند این است که تیم Frontend بدون حدس‌زدن دربارهٔ احراز هویت، شکل Request/Response، زمان قطعی‌شدن پرداخت، State Machine و خطاها بتواند با **پیاده‌سازی موجود** کار کند. این Backend سرویس Login/Refresh ندارد؛ آن بخش بر عهدهٔ Identity/Gateway است.

## ۱. سه سطح دسترسی کاملاً متفاوت داریم

| نوع Frontend | احراز هویت | مسیرهای مجاز |
| --- | --- | --- |
| **پنل مشتری** | Login از Identity و Token معتبر در Gateway؛ Gateway هویت و Permission را به BNPL تزریق می‌کند | اعتبار، Contract، اقساط، Repayment و Payment History (بدون Create مستقیم checkout-decision) |
| **پنل Merchant** | همان Gateway، ولی با هویت Merchant و Permissionهای Merchant | Merchant Profile، Branch، Sales، مدیریت Terminal و API Key |
| **Hosted Checkout خود BNPL** | توکن عمومی Checkout با پیشوند `cs_` و OTP برای Confirm؛ بدون JWT Gateway | فقط `/api/v1/checkout-sessions/{checkout_session_token}` و زیرمسیرهای آن |
| **Backend پارتنر** | `X-Terminal-Id` + `X-API-Key` | فقط `/api/v1/partner/**`؛ این سطح مربوط به Browser نیست |

**هیچ‌وقت این مرزها را مخلوط نکنید.** Frontend نباید هدرهای `X-Auth-*` را خودش بسازد، Terminal API Key را در Browser قرار دهد، یا روی Hosted Checkout از مشتری JWT پنل را بخواهد. BNPL هویت را از Gateway می‌گیرد؛ Gateway باید توکن را تأیید، هدرهای جعلی را حذف و مقادیر معتبر را تزریق کند.

## ۱ـالف. دو محصول اعتباری مستقل (غیرقابل ادغام)

BNPL اکنون **دو محصول اعتباری مستقل** دارد. موجودی، واجدشرایط بودن، exposure و تصمیم checkout آن‌ها **هرگز نباید با هم جمع یا جایگزین** شود.

| Credit kind | معنا | طرح واقعی financing_plan | زمان‌بندی معمول |
| --- | --- | --- | --- |
| `pay_in_installments` | حساب اعتباری اقساطی | کد و نسخهٔ واقعی طرح | طبق شرایط طرح برگشتی |
| `pay_next_month` | اعتبار ماهانه / معوق | **ندارد** — بدون برچسب `pay_in_N` | یک قسط در **۰۰:۰۰ Asia/Tehran روز ۱ ماه جلالی بعدی** پس از فعال‌سازی قرارداد (سیاست **v3**) |

**`credit_kind` با `financing_plan` یکی نیست.** اولی حساب اعتباری مستقل را مشخص می‌کند و دومی کد و نسخهٔ واقعی، تعداد اقساط و الزام پرداخت اولیه را نمایش می‌دهد. ماهانه یک قسط دارد و می‌تواند طرح واقعی خودش را داشته باشد.

**ظرفیت و خرج‌کردنی:** `limit_amount_minor` سقف است. `outstanding_amount_minor` exposure متعهدشده است. `remaining_amount_minor` برابر limit منهای outstanding است و هنگام مسدود بودن خرید همچنان نمایش داده می‌شود. `available_amount_minor` فیلد سازگاری قدیمی است؛ کلاینت‌های جدید `remaining_amount_minor` و `spendable_amount_minor` را ترجیح دهند. `spendable_amount_minor` مبلغ قابل خرید **هم‌اکنون** است و وقتی `purchase_allowed=false` برابر صفر است. **`CreditScope` و وضعیت عضویت سازمانی در API/UI عمومی نباید نمایش داده شوند**؛ فقط از `purchase_allowed` و `credit_usage` استفاده کنید.

**قاعده تأمین مالی فعال (لانچ):** فقط تأمین کامل (`full-financing-only`). اگر موجودی همان محصول کافی نباشد، تصمیم/آفر **رد** می‌شود. قواعد catalog برای مابه‌التفاوت پیش‌پرداخت و excess-financing **غیرفعال**اند — UI مسیر پیش‌پرداخت جزئی را به‌عنوان رفتار production نسازید.

**Exposure:** اعتبار قابل‌استفاده = سقف محصول − اصل معوق **فعال** همان CreditAccount. Decision/Offer و قرارداد `payment_pending` موجودی را کم نمی‌کنند. مصرف اعتبار فقط با `active` شدن قرارداد است.

**محدودیت خرید جدید (`credit_usage`):** اقساط due/overdue می‌تواند همه محصولات را محدود کند؛ چرخه ماهانه پرداخت‌نشده می‌تواند فقط `pay_next_month` را محدود کند (`previous_month_unpaid`).

**سررسید ماهانه:** کامنت قدیمی v3 گاهی «پایان روز ۱» گفته؛ پیاده‌سازی واقعی **شروع روز ۱ (۰۰:۰۰ Asia/Tehran)** ماه جلالی بعدی است. همان `due_at` سرور را نمایش دهید.


## ۲. تنظیم Client، آدرس‌ها و Headerها

برای هر محیط، مقدار Origin Gateway، آدرس Identity Service و Origin/Route رابط Hosted Checkout باید توسط تیم Deployment مشخص شود. خود مخزن، Host نهایی را تضمین نمی‌کند. درخواست‌های Backend از `/api/v1` شروع می‌شوند؛ نه `/bnpl/api/v1`.

### درخواست پنل احرازشده

~~~http
GET /api/v1/credits HTTP/1.1
Host: api.example.test
Authorization: Bearer <identity-access-token>
Accept: application/json
Accept-Language: fa-IR
X-Request-Id: <optional-uuid>
X-Correlation-Id: <optional-id>
~~~

این‌ها را **از Browser ارسال نکنید**: `X-Auth-Subject-Id`، `X-Auth-Tenant-Id`، `X-Auth-Context-Id`، `X-Auth-Permissions`. Envoy آن‌ها را بعد از احراز هویت تزریق می‌کند و `middleware.AuthContext.Attach` در BNPL می‌خواند. CORS باید Origin واقعی Frontend را در Gateway مجاز کرده باشد؛ CORS جایگزین احراز هویت نیست.

### درخواست Hosted Checkout

~~~http
GET /api/v1/checkout-sessions/cs_<64-hex-chars>
Accept: application/json
Accept-Language: fa-IR
~~~

نه `Authorization` لازم است، نه Terminal Key و نه `X-Auth-*`. توکن `cs_` یک Locator حدس‌نزدنی است و نباید در Analytics، Log، Referrer، URL شخص ثالث یا LocalStorage پخش شود. Backend روی این مسیرها `Cache-Control: no-store` و `Referrer-Policy: no-referrer` اعمال می‌کند. هر سه سطح باید از HTTPS استفاده کنند.

هدرهای `X-Trace-Id`، `X-Request-Id` و `X-Correlation-Id` صرفاً برای پیگیری خطا هستند؛ آن‌ها مجوز دسترسی نیستند.

## ۳. قرارداد سراسری پاسخ‌ها

### موفقیت

ساختار عادی:

~~~json
{
  "data": {
    "status": "active"
  },
  "meta": {
    "status": "success",
    "code": "CUSTOMER_CREDIT_RETRIEVED",
    "message": "Customer credit summary returned.",
    "http_status_code": 200,
    "timestamp": "2026-11-04T12:00:00Z",
    "trace_id": "a1b2c3d4-e5f6-4890-abcd-ef1234567890",
    "request_id": "b2c3d4e5-f6a7-4901-bcde-f12345678901"
  }
}
~~~

این فقط **نمونهٔ ساختار** است؛ `data` و `meta.code` واقعی برای هر Endpoint فرق می‌کند. `meta.correlation_id` و `meta.pagination` اختیاری‌اند. `meta.status` همیشه `success` است و `meta.http_status_code` کد HTTP را تکرار می‌کند. `meta.message` ممکن است ترجمه شود؛ برای Branch منطقی از متن پیام استفاده نکنید.

### خطا

خطا **داخل `data/meta` نیست**:

~~~json
{
  "code": "VALIDATION_FAILED",
  "message": "Request validation failed.",
  "trace_id": "a1b2c3d4-e5f6-4890-abcd-ef1234567890",
  "details": {
    "fields": ["Idempotency-Key"],
    "violations": [
      {
        "code": "REQUIRED",
        "message": "Required header is missing.",
        "fields": ["Idempotency-Key"]
      }
    ],
    "retry_after_seconds": 30
  }
}
~~~

فیلد `details` و بخش‌های داخلی آن اختیاری‌اند. خطاهای رایج: `400` ورودی نامعتبر، `401` عدم احراز هویت، `403` فقدان مجوز، `404` عدم وجود یا عدم مالکیت، `409` Conflict، `422` رد درخواست یا Validation، `429` محدودیت تعداد درخواست، `502` خطای Provider، `503` عدم دسترس‌پذیری و `500` خطای داخلی.

**قواعد Client:**
- HTTP Status را بررسی کنید و Success/Error را با دو مدل جدا Parse کنید.
- `code` و `meta.code` ماشین‌خوان هستند؛ `message` برای نمایش است.
- برای POST مالی، یک `Idempotency-Key` ثابت به‌ازای هر نیت کاربر ساخته و بعد از Timeout **همان Key** را استفاده کنید. برای نیت تازه Key تازه بسازید.
- Retry خودکار و بی‌وقفهٔ POST مالی ممنوع است؛ بعد از نتیجهٔ مبهم Read مجاز و معتبر انجام دهید.
- لغو `fetch` به معنای Rollback شدن عملیات Backend نیست.
- همهٔ `*_minor`ها اعداد صحیح دقیق‌اند. از Floating Point و تبدیل ضمنی ریال/تومان استفاده نکنید. برای اعداد بزرگ و JavaScript دقت عددی را بررسی کنید.
- زمان‌ها `RFC3339` هستند. تاریخ سررسید را خودتان محاسبه نکنید؛ مقادیر Backend را نمایش دهید.

## ۴. نقشهٔ APIهای پنل مشتری

همهٔ مسیرهای زیر با هویت Gateway و permissionهای زیر کار می‌کنند. Frontend فقط به Gateway احراز هویت می‌کند و هرگز `X-Auth-*` جعلی نمی‌سازد.

| Method | Path | Permission | Status |
| --- | --- | --- | --- |
| `GET` | `/api/v1/credits` | `bnpl:creditlimits:read:self` | `200` |
| `POST` | `/api/v1/credit-requests` | `bnpl:creditlimits:create:self` | `201` تخصیص جدید؛ `202` درخواست Pending جدید؛ `200` تکرار یا رد درخواست |
| `POST` | `/api/v1/contracts/{contract_id}/cancel` | `bnpl:contracts:cancel:self` | `202` / `200` |
| `GET` | `/api/v1/contracts` | `bnpl:contracts:read:self` | `200` |
| `GET` | `/api/v1/contracts/{contract_id}/installments` | `bnpl:installments:read:self` | `200` |
| `GET` | `/api/v1/installments` | `bnpl:installments:read:self` | `200` |
| `POST` | `/api/v1/repayments` | `bnpl:payments:start:self` | `202` |
| `GET` | `/api/v1/payments/{payment_id}` | `bnpl:payments:read:self` | `200` |
| `POST` | `/api/v1/payments/{payment_id}/retry` | `bnpl:payments:start:self` | `202` |
| `GET` | `/api/v1/payments` | `bnpl:payments:read:self` | `200` |

## ۵. اعتبار مشتری و شروع استفاده

### ۵.۱ خواندن همهٔ محصولات (پیش‌فرض)

`GET /api/v1/credits` **بدون** `credit_kind` هر دو محصول را برمی‌گرداند:

~~~json
{
  "data": {
    "status": "assigned",
    "credits": [
      {
        "credit_kind": "pay_in_installments",
        "status": "active",
        "credit_usage": { "status": "allowed" },
        "limit_amount_minor": 2000000000,
        "available_amount_minor": 500000000,
        "spendable_amount_minor": 500000000,
        "purchase_allowed": true,
        "currency": "IRR",
        "expires_at": "2027-11-19T10:41:34Z",
        "credit_request": { "id": "00000000-0000-4000-8000-000000000001", "status": "approved", "requested_at": "2026-11-19T12:00:00Z" }
      },
      {
        "credit_kind": "pay_next_month",
        "status": "active",
        "credit_usage": { "status": "restricted", "reason": "previous_month_unpaid" },
        "limit_amount_minor": 30000000,
        "available_amount_minor": 0,
        "spendable_amount_minor": 0,
        "purchase_allowed": false,
        "currency": "IRR",
        "expires_at": "2027-11-19T10:41:34Z",
        "credit_request": { "id": "00000000-0000-4000-8000-000000000002", "status": "approved", "requested_at": "2026-11-19T12:00:00Z" }
      }
    ]
  },
  "meta": { "code": "CUSTOMER_CREDIT_RETRIEVED", "http_status_code": 200 }
}
~~~

**`data.status` تجمیعی:** `not_assigned` | `partially_assigned` | `assigned`.

**وضعیت هر محصول (`credits[].status`):** `active` | `not_assigned` | `expired`.

**`credit_request.status`:** `pending` | `processing` | `approved` | `rejected` | `canceled`. پیش از ثبت درخواست این فیلد وجود ندارد و مستقل از وضعیت حساب اعتبار است.

**فیلدهای هر محصول:** `credit_kind`، `status`، `limit_amount_minor`، `outstanding_amount_minor`، `remaining_amount_minor`، `available_amount_minor`، `spendable_amount_minor`، `purchase_allowed`، `credit_usage`.

**`credit_usage.status`:** `allowed` | `restricted` | `unavailable`. برای `restricted`، `reason` عمومی شامل `previous_month_unpaid`، `collections_default`، `collections_due`، `credit_usage_restricted` (مسدودسازی scope/عضویت بدون افشای scope). CTA خرید را از `purchase_allowed` و `spendable_amount_minor` بگیرید.

**تعلیق عضویت سازمانی:** ممکن است `limit` و `available` نمایش داده شود ولی `purchase_allowed=false` و `spendable_amount_minor=0` باشد؛ بازپرداخت اقساط همچنان مجاز است.

**پایان عضویت سازمانی:** محصول مربوطه می‌تواند `status=not_assigned` شود؛ آن را اعتبار شخصی قابل مصرف نشان ندهید.

**حضور فیلدهای پولی:** فقط در `active` (به‌همراه `purchase_allowed` و `spendable_amount_minor`)؛ برای `not_assigned`/`expired` صفر جعلی نسازید. همیشه **دو کارت محصول** بسازید و `available_amount_minor` / `spendable_amount_minor` را جمع نکنید.

اگر تجمیعی `not_assigned` باشد، ابتدا `credit_request` را بررسی کنید. `CREDIT_REQUEST_RECEIVED` نشان‌دهنده ثبت موفق درخواست در انتظار است، نه رد اعتبار. در `CREDIT_REQUEST_REJECTED` با دلیل `CREDIT_REQUEST_IDENTITY_MISMATCH` درخواست جدید لازم است. متن `meta.message` را نمایش دهید.

#### فقط یکی assign شده / هیچ‌کدام / یکی restricted

همان شکل `credits[]` را حفظ کنید؛ برای محصول بدون assign فیلدهای پولی را حذف‌شده بگذارید؛ برای `restricted` CTA خرید جدید آن محصول را غیرفعال کنید.

### ۵.۲ کوئری سازگار تک‌محصولی

`GET /api/v1/credits?credit_kind=pay_in_installments`
`GET /api/v1/credits?credit_kind=pay_next_month`

پاسخ **تخت قدیمی** است (بدون `credits[]`). parser دو شکل را قاطی نکنید. `credit_kind` نامعتبر → خطای validation.

### ۵.۳ آغاز تخصیص اعتبار

~~~http
POST /api/v1/credit-requests
Authorization: Bearer <access-token>
~~~

بدون body. فقط Bearer JWT مشتری را بفرستید. BNPL با Subject تأییدشدهٔ گیت‌وی از Customer Reference شواهد هویتی فعلی را می‌گیرد؛ Customer باید `ACTIVE` باشد. ارسال شمارهٔ موبایل، claim موبایل یا هدر داخلی از مرورگر لازم نیست.

**بدون `credit_kind`:** درخواست هر دو محصول را ثبت می‌کند. `result`: `created` | `already_assigned` | `pending` | `denied`. در وضعیت Pending به‌جای تصمیم و حساب اعتباری، `credit_request` بازگردانده می‌شود. پیش‌فرض هر دو محصول غیرفعال است؛ درخواست کاربران عمومی ثبت و نگهداری می‌شود. HTTP `201` برای تخصیص جدید، `202` برای درخواست Pending جدید و `200` برای تکرار یا رد درخواست. حساب دوم شخص ممکن است Pending بدون شناسه درخواست حساب اول دریافت کند.

**با `?credit_kind=`:** پاسخ تک‌محصولی legacy.

Policy سمت سرور لیست مرتب FinancingPlan را resolve می‌کند؛ طول طرح را hard-code نکنید و فیلدهای `financing_plan` / زمان‌بندی برگشتی را بخوانید.

## ۶. خرید: Partner Session + Hosted (online و POS)

در فاز ۵ مسیرهای `POST /api/v1/checkout-decisions` و
`POST /api/v1/checkout-decisions/{id}/contracts` **حذف** شدند. POS فیزیکی و
online هر دو از **Partner Checkout Session** + **Hosted Checkout** استفاده
می‌کنند.

مسیر خلاصه:

1. Backend پذیرنده Session می‌سازد (`POST /partner/checkout-sessions`)؛ Channel از Terminal می‌آید؛ نگاشت دستگاه POS از Outlet احرازشده در سمت سرور خوانده می‌شود.
2. `PUT .../credit-kind` اختیاری فقط **Preference** است (پیش‌فرض UI) — Offer نمی‌سازد.
3. مشتری در Hosted: GET گزینه‌ها → `PUT .../selection` → OTP → Confirm (بخش ۱۰).
4. Backend پذیرنده Inquiry را Poll می‌کند و `POST .../verify` می‌زند.

قرارداد کامل Partner: [partner-checkout.md](../integration/partner-checkout.md).
لینک پرداخت از موتور مشترک تأمین مالی و قرارداد استفاده می‌کند ولی اعتبارنامهٔ ترمینال ندارد؛ مسیرهای JWT در بخش ۱۰ آمده‌اند.

## ۷. داشبورد اقساط، تاریخچه و بازپرداخت

### خواندن داده‌ها

- `GET /api/v1/contracts`: قراردادهای `active`/`canceling` با `credit_kind` و `financing_plan` ثابت و اختیاری.
- `GET /api/v1/contracts/{id}/installments`: شامل `credit_kind`، `financing_plan?`، `installments[]`، `next_payable_installment?`. ماهانه یک قسط دارد.
- `GET /api/v1/installments`: شیء با `installments[]` و `repayment` سراسری؛ فیلدهایی مانند `customer_payable_amount_minor` (nullable)، `principal_amount_minor`، `late_fee_amount_minor`، `grace_period_days`، `next_payable` (صرفاً نماینده برای نمایش)، `next_payable_installments[]` (همه اقساط پرداخت‌نشده در اولین روز تجاری و موانع مشاهده‌شده)، `payment_block_reason`، `has_pending_payment`.
- `GET /api/v1/payments`: پرداخت‌های نهایی قدیمی و تخصیص‌های ثبت‌شده Collection را یکجا برمی‌گرداند. `record_type` نوع رکورد (`payment_attempt` یا `collection_settlement`) را مشخص می‌کند. برای Collection فقط شناسه‌های داخلی BNPL یعنی `collection_id` و `receipt_id` (رکورد تسویه محلی)، مبلغ، ارز و زمان تکمیل نمایش داده می‌شود. این رکورد فقط پس از ثبت قطعی اثر مالی FC نمایش داده می‌شود؛ Claim فعال نیز در `has_pending_payment` لحاظ می‌شود.

لیست خالی با `200` عادی است. جریمه و next-payable را سمت کلاینت حساب نکنید.

### بازپرداخت یکپارچه (یک یا چند قسط)

فرانت صرفاً شناسهٔ اقساط BNPL را ارسال می‌کند. مبلغ، ارز، Provider، URLهای بازگشت و تخصیص مالی از سمت سرور تعیین می‌شوند. پرداخت یک قسط و چند قسط یک API و یک فرمان Create ماندگار دارند.

~~~http
POST /api/v1/repayments
Authorization: Bearer <access-token>
Idempotency-Key: repayment-unique-intention
Content-Type: application/json

{"installment_ids":["0a1b2c3d-4e5f-6789-abcd-ef0123456789"]}
~~~

پاسخ موفق `202` است؛ در replay دقیق نیز شناسه ثابت می‌ماند. شناسهٔ پرداخت در `data.payment.id` و مبلغ، ارز، وضعیت و اقدام بعدی در `data.payment` قرار دارند: `amount_minor`، `currency`، `status`، `next_action`، `expires_at?` و `redirect_url?`. اگر URL معتبر وجود ندارد، مرورگر را هدایت نکنید. شناسه‌های فنی FC منتشر نمی‌شوند.

- ۱ تا ۱۰۰ قسط متمایز و حداکثر مبلغ واقعی پرداخت **۲٬۰۰۰٬۰۰۰٬۰۰۰ ریال، شامل خود سقف**؛ این سقف به ارزش کل قرارداد یا اعتبار مربوط نیست.
- روز سررسید در سطح کل مشتری، مستقل از قرارداد، محصول، پذیرنده و حساب اعتبار ملاک است. قبل از روز بعد، همهٔ بدهی روزهای قبل باید تسویه یا انتخاب شوند؛ اقساط هم‌روز اولویت داخلی ندارند. نامعلوم بودن A مانع B/C هم‌روز نیست ولی مانع D روز بعد است. بیش از ۱۰۰ قسط هم‌روز را می‌توان در چند پرداخت مستقل پرداخت کرد.
- `GET /api/v1/payments/{payment_id}` برای خواندن وضعیت همان پرداخت: `processing`، `requires_customer_action`، `pending_review`، `succeeded`، `released`، `failed`، `expired`. فقط `succeeded` نشان‌دهنده ثبت تسویهٔ معتبر FC در BNPL است؛ ۲۰۲، ریدایرکت یا موفقیت درگاه به‌تنهایی تسویه نیست.
- `POST /api/v1/payments/{payment_id}/retry` بدون بدنه و با همان کلید Create برای Recovery دقیق است. جایگزینی SEP نیازمند رضایت صریح، `sep_retry` و کلید پایدار مخصوص همان عملیات است. هنگام timeout کلید یا ترکیب را تغییر ندهید.
- Claim فعال در وضعیت نامعلوم/ناموفق/منقضی حفظ می‌شود، مگر ثبت تسویه یا رسید Release معتبر FC. API عمومی Start و Release یا مسیر Legacy جایگزین وجود ندارد. بعد از Release معتبر، شناسه‌های اقتصادی ثابت در ترکیب جدید قابل استفاده‌اند.

CollectionPayment 2.0.0 کاندیدا از Proto تحویلی v1 پیاده شده؛ فعال بودن آن در محیط واقعی FC همچنان معیار پذیرش خارجی است. اجزای فاقد اختیار مالی رد می‌شوند. مسیرهای Checkout مبتنی بر Token مرز مجوز مستقل دارند. شناسهٔ پرداخت اولیه از قرارداد به‌صورت ثابت و ایندکس‌شده مشتق می‌شود، نه از Attempt. GET عمومی فقط با تطبیق دقیق Subject/Tenant/Context و مالکیت قرارداد، مبلغ و نتیجه مالی Checkout را بدون لینک پرداخت نمایش می‌دهد. اگر محدودهٔ Tenant/Context در Attempt ثبت نشده باشد یا تطبیق نکند، GET و Retry عمومی خطای ۴۰۴ می‌دهند؛ حتی پس از تکمیل پرداخت از مسیر مجاز وضعیت همان Checkout استفاده کنید. برای retry خرید باید همان Confirm مجاز (شامل Token، OTP، نسل Offer و رضایت SEP در صورت نیاز) استفاده شود؛ در صورت تطبیق محدودهٔ ثبت‌شده، Retry عمومی بدون این اختیار خطای ۴۰۹ با violation `CHECKOUT_CONFIRMATION_REQUIRED` برمی‌گرداند. وضعیت مالی پرداخت را از وضعیت خرید جدا نگه دارید.

### لغو Contract

`POST /api/v1/contracts/{contract_id}/cancel` با `Idempotency-Key` و `{"reason":"customer_requested"}`. در `canceling` هنوز «لغو شده» نشان ندهید.

### لینک کوتاه پیامک بازپرداخت

یادآورهای پیامکی به `https://<SHORT_LINK_PUBLIC_HOST>/s/<CODE>` اشاره می‌کنند و BNPL با `302` به یک صفحهٔ **ثابت** ریدایرکت می‌کند (هیچ کد، شناسهٔ قسط یا شناسهٔ مشتری در URL نیست). قرارداد کامل: [لینک کوتاه پیامک بازپرداخت ← صفحهٔ اقساط](repayment-short-link-redirect.fa.md).

## ۸. Pagination

| API | Mode | پارامترها و ترتیب |
| --- | --- | --- |
| `GET /contracts` | Keyset | `limit` (پیش‌فرض ۲۰، حداکثر ۱۰۰)، `after_id` + `after_created_at`؛ نزولی |
| `GET /payments` | Keyset | همان؛ نزولی |
| `GET /installments` | Keyset | `limit`، `after_id` + `after_due_at`؛ صعودی |
| `GET /merchant/outlets` | `pagination=keyset` یا `pagination=page` | Keyset: `limit` و `after_id` + `after_created_at`؛ Page: `page` و `limit` |
| `GET /merchant/sales` | همان | همان |

اطلاعات صفحه‌بندی در **`meta.pagination`** است، نه لزوماً در `data`. برای Keyset از `has_next` و `keyset.next_after_id` به همراه `next_after_created_at` یا `next_after_due_at` استفاده کنید. Cursor را از ردیف آخر حدس نزنید. در Page mode از `pagination.page.current_page`، `total_pages`، `total_items` و `page_size` استفاده کنید. فهرست خالی با HTTP 200 طبیعی است.

## ۹. پنل Merchant

### پذیرندهٔ جدید: مشاهدهٔ محصولات، ثبت درخواست و پیگیری

برای پذیرندهٔ بدون شعبه و گردش Draft / Master / Point در توسعه، [راهنمای مستقل Wizard فعال‌سازی BNPL](merchant-bnpl-activation-frontend.fa.md) را ببینید. گردش زیر مربوط به Participation مبتنی بر Outlet است.

قرارداد کامل پیاده‌سازی پنل در
[فعال‌سازی BNPL در پنل Merchant](merchant-bnpl-enablement.fa.md) است.
خلاصهٔ زیر همان جریان را کوتاه نگه می‌دارد.

ثبت حقوقی و تجاری از مسیر Merchant آغاز می‌شود. در BNPL احراز هویت،
Permission عملیات و Workspace معتبر هر کدام جدا لازم‌اند. مرورگر نباید
هدرهای مورد اعتماد Actor یا Workspace را خودش به‌عنوان مدرک دسترسی بسازد.

۱. فهرست را از `GET /api/v1/merchant/financing-eligibilities` و
`GET /api/v1/merchant/purchase-channel-eligibilities` حتی پیش از تشکیل
پروفایل BNPL بخوانید. نسخهٔ منتشرشده و نوع اعتبار واقعی را نشان دهید.
فیلد `selectable_for_initial_participation` برای انتخاب در درخواست اول است.
برای صلاحیت اضافه، `rule.requestable` در طرح و `requestable` در کانال را
بخوانید. تأیید نسخهٔ دقیق و آمادگی فروش دو وضعیت جدا هستند. دارندهٔ Scope
انتخابی با Permission خواندن فقط Catalog عمومیِ داخل پنل را می‌بیند، نه
صلاحیت و آمادگی سراسری پذیرنده. نرخ و مدت دلخواه از رابط ارسال نشود.

۲. `POST /api/v1/merchant/participation-requests` کد طرح‌ها، کانال‌ها و در صورت
وجود Outletهای انتخابی را می‌گیرد. حداقل یک طرح و حداقل یک کانال الزامی
است. فهرست Outlet می‌تواند خالی باشد.
Permission جاری، Scope سراسری و در اتصال هدف، شاهد معتبر آمادگی تسویه،
شرط‌هایی جدا از قابل‌انتخاب‌بودن طرح‌اند.

۳. خلاصهٔ وضعیت محلی را از `GET /api/v1/merchant/participation/status`
و سابقه را از `GET /api/v1/merchant/participation-requests` بگیرید. ثبت، خلاصه و
سابقه Scope سراسری می‌خواهند و Permission خواندن از ثبت جداست. نبود درخواست یا
پروفایل خطا نیست. گام بعدی کسب‌وکار جای مجوز اجرای آن را نمی‌گیرد.
`readiness.commercial_terms_ready` فقط با شرایط تجاری معتبرِ ثبت‌شده در پروفایل مثبت می‌شود. پیشنهاد در انتظار بررسی یا ردشده کافی نیست. در نبود شرایط معتبر، پیام «شرایط تجاری پذیرنده هنوز تأیید نشده است» را برای `MERCHANT_COMMERCIAL_TERMS_REQUIRED` نمایش دهید؛ `local_ready` در این حالت خاموش است.
برای آمادگی محلی، حداقل یک طرح تأییدشده، قابل اجرا و در نسخهٔ جاری باید در
سقف مدت بازپرداخت پذیرنده جا بگیرد. اگر هیچ طرح واجد شرایطی در سقف نباشد
و دلیل آن عبور طرح تأییدشده از سقف باشد، برای
`FINANCING_TENURE_EXCEEDS_COMMERCIAL_TERMS` بنویسید: «مدت بازپرداخت
طرح‌های تأییدشده بیشتر از سقف مجاز پذیرنده است.» این مانع صلاحیت ثبت‌شده
را لغو نمی‌کند؛ آن را جداگانه نمایش دهید.
آمادگی تسویهٔ نامعلوم را موفق نشان ندهید. فعال‌سازی علاوه بر تأیید درخواست
و قواعد فعلی، به Outlet معتبر فروش و توافق‌نامهٔ مؤثر نیاز دارد.

اگر پذیرنده یا طرف حقوقیِ توافق‌نامه با مرجع محلی هم‌خوان نباشد،
توافق‌نامه در وضعیت محلی مؤثر نیست و `enabled` طرح مالی خاموش است، حتی
اگر تأیید همان نسخهٔ طرح همچنان ثبت شده باشد. این رفتار در صورت نبود
شاهد کافی یا عقب‌بودن پروفایل از نسخهٔ ثبت‌شده در توافق‌نامه یا آخرین نسخهٔ
رسمی مشاهده‌شدهٔ Merchant نیز برقرار است. عقب‌بودن نسخه به‌معنای تغییر
قطعی طرف قرارداد نیست. بعد از همگام‌سازی، اگر Subject همچنان منطبق و سایر
شروط برقرار باشند، آمادگی برمی‌گردد. طرح‌های منتشرشده همچنان در فهرست دیده می‌شوند.
کدهای ثابت این وضعیت‌ها به‌ترتیبِ نوع مشکل عبارت‌اند از
`AGREEMENT_CONTRACTING_SUBJECT_MISMATCH` (مغایرت طرف قرارداد)،
`AGREEMENT_LEGAL_ATTRIBUTION_UNCONFIRMED` (شاهد ناکافی در سند)،
`MERCHANT_CONTRACTING_SUBJECT_UNCONFIRMED` (طرف فعلی نامشخص) و
`MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE` (مرجع محلی قدیمی).
این کدها ممکن است مربوط به سند جایگزینِ در انتظار پذیرش هم باشند.
سند جایگزین نامعتبر برای پذیرش پیشنهاد نمی‌شود؛ توافق‌نامهٔ معتبر فعلی
می‌تواند مؤثر بماند. پاسخ، شاهد حقوقی خام را برنمی‌گرداند. این خواندن‌ها
به Merchant یا Identity تماس نمی‌زنند و `settlement_readiness` همچنان
`unknown` است.

ساختار قطعی پاسخ از REST و Swagger تولیدشده گرفته می‌شود. نگاشت هویت،
آمادگی تسویه و اختیار امضای بیرونی هنوز منتظر تأییدند. [راهنمای جاری](../integration/merchant/README.md).


این‌ها Routeهای Gateway-authenticated هستند، نه Partner API دارای Terminal Key.

| Method | Path | Permission |
| --- | --- | --- |
| `GET` | `/api/v1/merchant` | `bnpl:merchantprofile:read:merchant` |
| `GET` | `/api/v1/merchant/outlets` | `bnpl:outlets:read:merchant` |
| `GET` | `/api/v1/merchant/sales` | `bnpl:contracts:read:merchant` |
| `GET` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal` | `bnpl:merchantterminals:read:merchant` |
| `POST` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal` | `bnpl:merchantterminals:manage:merchant`؛ `Idempotency-Key` و بدنهٔ `{"purchase_channel":"online"}` یا `{"purchase_channel":"pos"}` الزامی و بدون پیش‌فرض |
| `POST` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/rotate` | همان؛ `Idempotency-Key` الزامی؛ Body اختیاری `{"grace_period_seconds":3600}` |
| `POST` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/{credential_id}/retire` | همان |

`GET /merchant` اطلاعات پروفایل از جمله `external_merchant_id`، `display_name`، `status`، `currencies`، `funding_models`، `settlement_models` و محدودیت‌ها را دارد. Branchها `external_outlet_id`، نوع `physical` یا `online` و وضعیت مستقل دارند.

**تاریخچهٔ فروش پذیرنده:** خرید Payment Link بعد از تکمیل خودکار، و خرید Online/POS فقط بعد از تأیید پذیرنده در تاریخچه می‌آید. `checkout_completed_at` و `completion_method` زمان و روش تکمیل فروش‌اند. `status` وضعیت فعلی قرارداد و `remaining_principal_amount_minor` ماندهٔ اصل بدهی است؛ مبلغ ناخالص اولیهٔ فروش در `requested_amount_minor` می‌آید. پرداخت کامل، نکول یا تغییر وضعیت لینک، فروش موفق را حذف نمی‌کند. فیلتر `purchase_channel=online|pos|payment_link` و مجوز فعلی شعبه اعمال می‌شوند. خرید معلق، ناموفق یا بدون تأیید لازم فروش محسوب نمی‌شود. این فهرست، گزارش لغو، استرداد یا تسویهٔ خالص نیست.

هر شعبه حداکثر یک Terminal دارد. `GET /merchant/outlets/{external_outlet_id}/terminal` همیشه لیست `data[]` برمی‌گرداند و می‌تواند خالی باشد؛ **کلید خام را برنمی‌گرداند**.

Provision/Rotate فقط هنگام صدور (و Replay مجاز همان درخواست در بازهٔ مربوطه) `api_key` را تحویل می‌دهد. آن را با UI نمایشی یک‌باره و Copy امن نشان دهید؛ در Redux، LocalStorage، Analytics، Log یا Crash Report ذخیره نکنید. `terminal_id` ممکن است بزرگ باشد؛ برای جلوگیری از افت دقت در JavaScript از String در State استفاده کنید.

**نکته:** کلید صادرشده باید به Backend پارتنر منتقل و آنجا نگهداری شود، نه اینکه پنل مرورگری با آن `/partner/**` را صدا بزند. برای Integration Merchant به مستند [Partner](../integration/partner-checkout.md) مراجعه کنید.

### گیت‌های admin پذیرنده (فاز ۵)

مسیرهای قدیمی `GET|PUT /api/v1/admin/merchants/{id}/credit-kinds…` **حذف**
شدند. آمادگی فروش با Eligibility فاز ۳ (Plan + Channel) کنترل می‌شود.

## ۱۰. Frontend میزبانی‌شدهٔ BNPL (Hosted Checkout)

Partner Backend قبلاً Checkout Session را ساخته و `checkout_url` را به مرورگر
تحویل داده است (online یا POS). UI میزبانی‌شده از توکن `cs_` استفاده می‌کند:

| Method | Path | کاربرد |
| --- | --- | --- |
| `GET` | `/api/v1/checkout-sessions/{checkout_session_token}` | رندر اولیه + `credit_options`؛ بدون OTP |
| `PUT` | `.../{checkout_session_token}/selection` | انتخاب CreditKind مشتری ⇒ Decision/Offer |
| `POST` | `.../{checkout_session_token}/otp-challenges` | صدور OTP برای Generation مشخص |
| `POST` | `.../{checkout_session_token}/confirm` | اعتبارسنجی OTP و تأیید خرید |
| `GET` | `.../{checkout_session_token}/confirmation-status` | Poll فقط‌خواندنی نتیجهٔ مبهم Confirm |
| `GET` | `.../{checkout_session_token}/return` | هدایت `302` به Return ثبت‌شدهٔ Merchant |
| `POST` | `.../{checkout_session_token}/cancel` | لغو در وضعیت مجاز |

`POST .../start` **حذف** شده است. online/POS هر دو با شماره + OTP کار می‌کنند؛
مسیر جداگانهٔ لینک پرداخت با ورود عادی مشتری در انتهای همین بخش آمده است.

### مرحلهٔ اول: GET

`GET` فیلدهایی مثل `status`، مبلغ، `evaluation_generation`،
`preferred_credit_kind?`، `default_credit_kind?`، `selected_credit_kind?`،
`credit_options[]`، `offer` فقط پس از selection، مقصد OTP ماسک‌شده و `expires_at`
برمی‌گرداند. GET فقط‌خواندنی است. Hosted گزینه‌ها را نشان می‌دهد و انتخاب را با
`PUT .../selection` می‌پذیرد؛ Preference فقط پیش‌فرض UI است.

### مرحلهٔ دوم: Selection

~~~http
PUT /api/v1/checkout-sessions/{checkout_session_token}/selection
Content-Type: application/json

{"credit_kind":"pay_in_installments","expected_evaluation_generation":1}
~~~

برای همان Kind ایدمپوتنت است؛ Kind متفاوت Generation را بالا می‌برد. اگر Offer رد
شد به OTP نروید.

### مرحلهٔ سوم: OTP

~~~http
POST /api/v1/checkout-sessions/{checkout_session_token}/otp-challenges
Content-Type: application/json

{"expected_evaluation_generation":1}
~~~

پاسخ شامل `otp_sent`، `otp_expires_at?`، `otp_next_issue_at?` و
`otp_availability?` است. Cooldown/Lockout را رعایت کنید.

### مرحلهٔ چهارم: CONFIRM

~~~http
POST /api/v1/checkout-sessions/{checkout_session_token}/confirm
Content-Type: application/json
Idempotency-Key: 550e8400-e29b-41d4-a716-446655440000

{"expected_evaluation_generation":1,"otp_code":"123456"}
~~~

- `reconfirm_required=true`: Offer تازه + OTP نسل جدید.
- `payment_required=true` همراه URL: Redirect؛ URL مدرک پرداخت نیست.
- `status=confirming/processing`: Pending.
- Timeout Confirm: `confirmation-status` را Poll کنید؛ اگر همان فرمان دوباره ارسال شد، **همان Key و همان نسل** را نگه دارید. OTP مصرف‌شده دوباره مجوز پرداخت نمی‌دهد؛ در صورت نیاز OTP تازه با همان Key فرمان قبلی دریافت کنید.
- `payment_required` فقط نیاز فعلی به پرداخت است، نه نوع اولیهٔ طرح. پس از پرداخت/تکمیل/لغو یا در حالت تطبیق مبهم، URL قدیمی را استفاده نکنید.
- فقط زمانی که `next_action=retry_payment` از GET معتبر دریافت شده، با تصمیم صریح کاربر Key تازه بسازید. مثال: `Idempotency-Key: 550e8400-e29b-41d4-a716-446655440001` و بدنهٔ `{"expected_evaluation_generation":1,"otp_code":"654321"}`. Key و نسل را برای Replay شبکه‌ای یا refresh حفظ کنید. Backend تلاش قبلی را انتخاب و کنترل می‌کند. پس از مصرف OTP و پاسخ گم‌شده از confirmation-status برای بازیابی وضعیت استفاده کنید؛ OTP مصرف‌شده را برای عملیات تازه به کار نبرید. درخواست اولیهٔ Confirm، حتی اگر تلاشش شکست بخورد، Retry تلقی نمی‌شود.

### مرحلهٔ پنجم: Recovery با Confirmation Status

`GET .../confirmation-status` فقط‌خواندنی است و عملیات مالی جدید نمی‌سازد. در
صورت نیاز به selection/OTP/Confirm برگردید. وقتی
`awaiting_merchant_verification` است پیام کوتاه پرداخت نشان دهید و سپس
`GET .../return` را صدا بزنید.

### مرحلهٔ ششم: RETURN

`GET .../return` فقط Navigation است. Merchant برای Fulfillment باید Inquiry را
تا `verify_pending` Poll کند و `POST .../verify` بزند.

### وضعیت‌های Session

مسیر معمول `open → confirming → processing → verify_pending → verified_by_merchant`
است. `canceled`، `expired` و `unavailable` وضعیت‌های Terminal هستند.

### لینک پرداخت: Checkout احرازشده و بازگشت مرورگر

| گام | مسیر | رفتار رابط |
| --- | --- | --- |
| صفحهٔ عمومی | `GET /api/v1/payment-links/{payment_link_token}` | مشخصات پذیرنده و نام شعبه در `outlet_display_name`؛ پاسخ معتبر نشانهٔ موفقیت پرداخت نیست. |
| ایجاد | `POST /api/v1/payment-links/{payment_link_token}/checkout-sessions` | پس از ورود، مبلغ `requested_amount_minor` و `currency` را با `Idempotency-Key` بفرستید. توکن Session در مسیر صفحهٔ میزبانی‌شده قابل بازیابی باشد. JWT به claim موبایل نیاز ندارد. |
| خواندن و ادامه | `GET /api/v1/payment-links/checkout-sessions/{checkout_session_token}` | مالک واردشده وضعیت، گزینه‌ها، نسل ارزیابی و Offer موجود را می‌خواند. |
| انتخاب | `PUT /api/v1/payment-links/checkout-sessions/{checkout_session_token}/selection` | `credit_kind` و `expected_evaluation_generation`؛ Offer را از سرور نمایش دهید. |
| تأیید | `POST /api/v1/payment-links/checkout-sessions/{checkout_session_token}/confirm` | `Idempotency-Key` اجباری و `expected_evaluation_generation` از پیشنهاد پذیرفته‌شده؛ برای Retry صریح فقط پس از `payment_retry_available=true`، کلید تازه تولیدشده توسط Client را بفرستید. بدون OTP خرید و بدون ترمینال. |

یک لینک قابل‌استفادهٔ مجدد چند خرید مستقل می‌پذیرد. هر کلید در دامنهٔ مشتری و ریشهٔ لینک برای یک خرید است؛ در retry همان کلید و همان درخواست را بفرستید. پس از rotate خرید قبلی را با لینک تازه تکرار یا منتقل نکنید. خرید مستقل به کلید تازه نیاز دارد.

کد و نسخهٔ واقعی طرح، تعداد و سررسید اقساط، نیاز به پرداخت اولیه، اصل و هزینهٔ هر قسط، مبلغ امروز، مبلغ کل و انقضا را از پاسخ سرور بگیرید. مقدار غایب تخمین زده نشود. رد یک محصول الزاماً رد دیگری نیست. در `reconfirm_required=true` نسخهٔ تازهٔ Offer را نشان دهید و برای نسل تازه تأیید صریح بگیرید. نمونهٔ درخواست انتخاب: `{"credit_kind":"pay_in_installments","expected_evaluation_generation":2}`. [نمونهٔ پاسخ در نسخهٔ انگلیسی](bnpl-frontend.en.md#payment-link-authenticated-customer-checkout-and-browser-return) است.

اگر `payment_required` برقرار بود و Confirm نشانی `redirect_url` داد، مشتری را به آن هدایت کنید. مرورگر از Financial Core به `/checkout/{checkout_session_token}` برمی‌گردد. در صورت نیاز ورود عادی دوباره برقرار شود و پس از refresh وضعیت از مسیر احرازشده خوانده شود؛ توکن عمومی لینک یا حافظهٔ موقت تب لازم نیست. مسیرهای nested به همان نسخهٔ منبع اولیه وابسته‌اند. توکن‌ها به log یا analytics نروند. در `processing` نتیجهٔ GET ملاک است؛ بازگشت مرورگر نتیجهٔ مالی نیست. تکمیل Payment Link بعد از نتیجهٔ مرجع خودکار است و صفحهٔ Verify پذیرنده ندارد. ابطال یا انقضای لینک تعهد تازه را می‌بندد، نه مشاهدهٔ خرید، تطبیق دریافت وجه قبلاً مجاز یا بازپرداخت را. Offer تاریخی مجوز تأیید تازه نیست. پیش از ثبت نخستین قرارداد، نبود شواهد معتبر فعلی برای Subject جلو تعهد تازه را می‌گیرد؛ رابط نباید آن را شکست پرداختی تفسیر کند که قبلاً آغاز شده است. پذیرش مرورگر و اتصال مشترک طبق [FRONTEND-001](../coordination/frontend/README.md#frontend-001) باز است.

## ۱۱. جدول مدیریت خطا و State در Frontend

| شرایط | رفتار درست |
| --- | --- |
| `401` پنل | ورود مجدد از Identity؛ Header داخلی نسازید |
| `403` پنل | نبود Permission را توضیح دهید؛ Route Guard فقط UX است |
| `404` منابع غیرمتعلق | عدم دسترسی؛ دربارهٔ مالک منبع اطلاعات افشا نکنید |
| Credit `not_assigned` | CTA آغاز ارزیابی، نه موجودی صفر |
| Credit `expired` | CTA ارزیابی مجدد |
| Selection Hosted رد شد | Reason را نشان دهید؛ OTP نخواهید |
| تأمین مالی جزئی | نمایش دقیق `upfront_amount_minor` و Schedule سرور |
| Browser/PSP Return | Pending و Refresh وضعیت معتبر Backend |
| `has_pending_payment=true` یا `payment_block_reason` | غیرفعال‌کردن شروع پرداخت تکراری |
| Timeout پرداخت | Retry محدود همان Key، اول بررسی وضعیت |
| Contract `canceling` | نمایش «در حال لغو»، نه لغوشده |
| Selection Hosted موفق | نمایش Offer؛ درخواست OTP جداگانه |
| OTP Cooldown/Locked | استفاده از `otp_next_issue_at` و `otp_availability` |
| Offer نسل قدیمی | موافقت و OTP جدید |
| Confirm مبهم | Poll خواندنی؛ بدون موفقیت فرضی |
| Hosted `completed` | نمایش موفقیت و سپس Return معتبر |
| Hosted `expired/canceled/unavailable` | پایان فلو و جلوگیری از Mutation |
| `429` / `503` | Backoff محدود؛ استفاده از Retry Hint |
| بستن Tab/Cancel Fetch | عملیات Backend ممکن است انجام شده باشد؛ Read معتبر |

## ۱۲. زبان، ریال، زمان و RTL

- i18n REST فعلاً فقط **`fa-IR` و `en-US`** را پیاده کرده است. `Accept-Language` از هدر قدیمی `lang` اولویت بالاتری دارد و `Content-Language` زبان پاسخ را نشان می‌دهد. زبان ناشناخته به Default پیکربندی‌شده (معمولاً `en-US`) برمی‌گردد.
- `message`ها محلی‌سازی می‌شوند؛ `status`، `meta.code`، `error.code`، شناسه‌ها، کلیدهای JSON و مقدارهای ماشین‌خوان ترجمه نمی‌شوند.
- متن فارسی RTL و انگلیسی LTR باشد؛ UUID، URL، مبلغ و شناسه را در نمایش ایزوله کنید، **نه با دستکاری مقدار فنی**.
- مبالغ `minor unit` و دقیق‌اند. ریال/تومان را بدون تصمیم روشن UI تبدیل نکنید. `currency` مشخص‌کنندهٔ نمایش است.
- Timestampهای RFC3339 را به Locale موردنظر نمایش دهید و شمارش معکوس Expiration را جایگزین استعلام سرور نکنید.
- Error قابل‌فهم و دسترس‌پذیر نمایش دهید؛ کد فنی را برای لاگ و پشتیبانی نگه دارید.

## ۱۳. چک‌لیست پذیرش Frontend

- [ ] Origin از محیط پیکربندی شده و همهٔ مسیرها `/api/v1` دارند.
- [ ] پنل Customer/Merchant از Gateway Auth استفاده می‌کند؛ `X-Auth-*` ساخته نمی‌شود.
- [ ] Hosted Token/OTP مستقل از JWT و Terminal API Key است.
- [ ] Success `{data,meta}` از Error `{code,message,trace_id,details?}` جدا Parse می‌شود.
- [ ] `Idempotency-Key` درست مدیریت می‌شود؛ نتیجهٔ مبهم پرداخت Pending می‌ماند.
- [ ] `not_assigned` و `expired` با Credit صفر اشتباه نمی‌شوند.
- [ ] تحت قاعدهٔ لانچ full-financing-only، مسیر پیش‌پرداخت جزئی ساخته نمی‌شود؛ Schedule فقط از Backend نمایش داده می‌شود.
- [ ] Redirect درگاه تأیید پرداخت/فعال‌سازی Contract محسوب نمی‌شود.
- [ ] برای Repayment از `next_payable_installments[]` و `payment_block_reason` هر قسط استفاده شود. انتخاب مستقل اقساط هم‌روز مجاز است؛ انتخاب روز بعد به پرداخت یا انتخاب تمام بدهی روزهای زودتر نیاز دارد.
- [ ] Pagination از `meta.pagination` و Cursor واقعی استفاده می‌کند.
- [ ] Selection Offer می‌سازد؛ OTP از Endpoint مستقل گرفته می‌شود.
- [ ] Generation جدید، موافقت و OTP جدید می‌خواهد.
- [ ] Timeout Confirm با Poll خواندنی مدیریت می‌شود.
- [ ] API Key ترمینال فقط در صدور نمایش داده می‌شود و در Storage مرورگر نمی‌ماند.
- [ ] RTL/LTR، `fa-IR`، `en-US`، Refresh، Double-Click و Timeout تست شده‌اند.

## ۱۴. نقشهٔ سورس و موارد وابسته به Deployment

- Route/Auth: `pkg/adapter/restful/gin/routes/register.go`، `middleware/auth_context.go`، `middleware/hosted_hardening.go`.
- Credit/Contract: `customercreditrs/serdser.go`، `contractrs/`، `customerrs/`.
- Customer reads/Repayment: `customerrs/list_active_contracts.go`، `customerrs/list_unpaid_installments.go`، `customerrs/list_payments.go`، `installmentpaymentrs/serdser.go`.
- Merchant: `merchantrs/serdser.go`، `merchantterminalrs/resource.go` و `merchantterminalrs/serdser.go`.
- Hosted: `checkoutsessionrs/resource.go`، `hosted_external.go`، `select_selection.go`، `request_otp.go`، `confirmation_status.go`.
- Envelope/Locale/Pagination: `serdser/success_response.go`، `serdser/error_response.go`، `pkg/adapter/restful/i18n/locale.go`، `pagination/parse.go`.

فایل‌های REST بالا در `pkg/adapter/restful/gin` هستند، مگر آنکه مسیر کامل نوشته شده باشد.

**مواردی که خود Backend مشخص نمی‌کند:** URL واقعی Gateway، قرارداد Login/Refresh در Identity، سیاست امن Token Storage، Originهای CORS، آدرس UI Hosted، صفحهٔ Return در Merchant، نقش‌های استقرار و طرح گرافیکی. تیم Frontend باید این موارد را از Identity/Deployment/Product بگیرد؛ مقدار ساختگی در کد نگذارد.

**قاعدهٔ نگه‌داری:** تغییر هر Route، DTO، Permission یا State Machine باید هم‌زمان در [نسخهٔ فارسی](bnpl-frontend.fa.md) و [English](bnpl-frontend.en.md) اعمال شود.

### صدور لینک در پنل پذیرنده

در `POST /api/v1/merchant/payment-links` هدر `Idempotency-Key` و
`external_outlet_id` شعبهٔ انتخابی را بفرستید. این شناسه متعلق به
Merchant Service است. شناسه یا نوع مستقل Presence از کاربر نخواهید.
دسترسی پذیرنده و شعبه از Workspace معتبر تعیین می‌شود.


برای جریان رضایت صریح SEP و آزادسازی Snapshot شروع‌نشده، [راهنمای بازپرداخت](repayment-short-link-redirect.fa.md) را ببینید.

### وضعیت جداگانه درخواست جایگزینی پرداخت (FC V10)

در polling تأیید Hosted و GET Checkout لینک، وجود `sep_retry` فقط امکان ارائهٔ درخواست رضایت برای تلاش مشخص BNPL است، نه مجوز پرداخت تکراری. مقدار `previous_attempt_id` را از پاسخ همان Checkout بردارید؛ همراه mode، disclosure_version و تأیید صریح مشتری و کلید ثابت همان فرمان بفرستید. کد OTP Hosted نیز به همان فرمان مقید است. `admission_required` و `customer_consent_required` مانع تفسیر این داده به‌عنوان تأیید مالی هستند. متن `disclosure` نسخه‌دار و canonical است و `message` توضیح i18n درخواست است. مقدار `replacement_attempt_created=true` فقط ثبت تلاش جایگزین با هر دو مرجع مالی را نشان می‌دهد، نه پرداخت موفق؛ نبود این فیلد به معنی شکست قطعی نیست. `payment_retry_available` همچنان فقط مربوط به Retry معمولی با نتیجهٔ قطعی قبلی است.

در GET Batch، `provider_outcome` و `posting_outcome` مشاهدهٔ جداگانهٔ معتبر هستند؛ فقط `status=posted` تسویهٔ ماندگار BNPL را نشان می‌دهد. `replacement_attempt_created` در صورت وجود شواهد lineage صرفاً ساخت تلاش جایگزین را نشان می‌دهد، نه موفقیت آن. نبود فیلد اختیاری مساوی شکست یا مجوز پرداخت مجدد نیست. پس از انقضای Snapshot، مشاهدهٔ خواندنی همچنان ممکن است اما URL یا درخواست رضایت جدید اعلام نمی‌شود. هیچ شناسهٔ FC در این projection منتشر نمی‌شود.
