# فعال‌سازی BNPL پذیرندهٔ بدون شعبه

این راهنما برای پنل Merchant در **Build توسعهٔ BNPL** است. ثبت‌نام پایه، هویت پذیرنده و کانال‌های فروش از Merchant Service می‌آیند. Point یک نقطهٔ پذیرش BNPL است، نه Outlet و نه شعبه. مرحلهٔ فعلی را از Backend بخوانید، نه از حافظهٔ مرورگر یا وضعیت Participation قدیمی.

فرانت نباید از وضعیت فعال بودن Point، وجود پروفایل، یا صدور لینک پیش‌نمایش نتیجه بگیرد که خرید یا تسویه عملیاتی است. تصمیم مالی و مجوز فقط از فیلدهای صریح همین پاسخ‌ها خوانده شود.

## ماتریس قابلیت

| قابلیت | وضعیت |
| --- | --- |
| Wizard وضعیت، Draft، Seal، پذیرش Master/Annex، فعال‌سازی همان Point | پیاده‌سازی‌شده و در Build توسعه در دسترس |
| صدور لینک Point منتشرشده | `preview_only=false`؛ فعلاً در Build توسعه، مشروط به شواهد تجاری و حقوقی |
| مدیریت لینک Point: فهرست، مشاهده، ابطال، چرخش، تاریخچه | پیاده‌سازی‌شده روی همان APIهای موجود Merchant Payment Link |
| Resolve لینک منتشرشده، ساخت Checkout، انتخاب طرح و اقساط | پیاده‌سازی‌شده؛ ساخت/انتخاب پیشنهاد تعهد مالی نیست |
| تأیید مالی Checkout جدید Point | مشروط به گیت‌های فعلی و FC پیکربندی‌شده؛ نتیجهٔ `new_commitment_allowed` تضمین نهایی نیست |
| خرید واقعی، ثبت Entitlement عملیاتی، تسویه و payout | مسیر مشترک مالی پیاده‌سازی شده؛ نتیجهٔ محیط واقعی باید جداگانه تست شود، نه بر اساس Fake |
| شکست قطعی پیش‌پرداخت Point پس از تأیید مالی قبلی | همان Checkout در مهلت معتبر قابل Retry یا لغو امن است؛ خرید دوم تا تعیین تکلیف اصل تعهد مجاز نیست |

## ترتیب درخواست‌ها

۱. هنگام ورود یا بازگشت به Wizard، `GET /api/v1/merchant/onboarding/status` را بزنید.
۲. اگر پیش‌نویس ندارد، با `POST /api/v1/merchant/onboarding-draft` آن را باز کنید؛ این درخواست بدنه ندارد.
۳. کانال منتخب را با `PUT /api/v1/merchant/onboarding-draft/channel` و شناسهٔ کانال معتبر Merchant ثبت کنید.
۴. پس از تأیید کاربر، `POST /api/v1/merchant/onboarding-draft/seal` را با آخرین revision بزنید. Seal پروفایل موجود را حفظ یا یک پروفایل `pending_review` ایجاد می‌کند؛ فروش، قرارداد، شعبه و Point ایجاد یا فعال نمی‌شوند.
۵. پس از هر فرمان یا بعد از خروج و ورود مجدد، وضعیت را دوباره از GET بخوانید. در وضعیت انتظار، فرانت API ادمین را صدا نزند.
۶. وقتی Master یا Annex صادر شده و منتظر پذیرش است، سند دقیق را از `GET /api/v1/merchant/agreements/{id}/document` بگیرید. فقط پس از رضایت صریح کاربر، مسیر پذیرش مربوط به همان سند را صدا بزنید.
۷. وقتی `next_actions` شامل `activate_point` شد، برای Point منتخب `POST /api/v1/merchant/onboarding/points/{point_id}/activate` را بزنید. Backend بعد از بررسی خودکار شواهد، فقط همان Point را فعال می‌کند. فعال‌شدن یک Point پروفایل Merchant یا Pointهای دیگر را فعال نمی‌کند.
۸. اگر `can_issue_payment_link=true` و `next_actions` شامل `issue_payment_link` بود، لینک منتشرشدهٔ همان Point را صادر کنید. قابلیت صدور با آمادگی مالی لحظه‌ای فرق دارد.
۹. پس از صدور، لینک را با همان APIهای مدیریت فهرست/مشاهده/ابطال/چرخش/تاریخچه نگه دارید. توکن خام فقط در پاسخ صدور یا چرخش نمایش داده می‌شود.

### پیش‌نیازهای Merchant Service و اطلاعات استفاده‌شده

- هویت Merchant و Workspace از Gateway می‌آید. مرورگر هدرهای مورد اعتماد را نسازد.
- کانال فروش معتبر باید در Merchant Service وجود داشته باشد و در Draft انتخاب شود.
- BNPL پروفایل، وضعیت تجاری، طرف قرارداد و نسخهٔ مشاهده‌شدهٔ Merchant را از مراجع موجود می‌خواند؛ شعبه یا Outlet ساختگی برای پذیرندهٔ بدون شعبه ساخته نمی‌شود.
- انتخاب Point از فهرست `acceptance_points` در وضعیت Wizard انجام شود. Point منتخب `selected=true` دارد.

## هدرهای مشترک

Gateway این هدرها را تأمین می‌کند:

| هدر | معنی |
| --- | --- |
| `x-auth-subject-id` | Subject احرازشده |
| `x-auth-tenant-id` | Tenant |
| `x-auth-context-id` | Context کسب‌وکار |
| `x-auth-permissions` | مجوزهای تزریقی Gateway |

فرمان‌های Draft، پذیرش سند، فعال‌سازی Point، صدور لینک و چرخش به `Idempotency-Key` با UUID معتبر نیاز دارند. برای تکرار همان فرمان پس از timeout همان کلید و بدنه را بفرستید.

پاسخ موفق در envelope استاندارد `data` و `meta` است. کد خطا را از `code` بخوانید؛ متن ترجمه‌شده معیار تصمیم ماشینی نیست.

| HTTP | رفتار پیشنهادی فرانت |
| --- | --- |
| 400 | ورودی یا کلید نامعتبر؛ بدون اصلاح تکرار نکنید |
| 401 | نشست معتبر نیست؛ دوباره وارد شوید |
| 403 | مجوز یا Workspace کافی نیست؛ retry خودکار نکنید |
| 404 | منبع در دامنهٔ پذیرنده نیست، یا route در Build مورد استفاده فراهم نیست |
| 409 | تعارض revision، idempotency یا وضعیت؛ وضعیت تازه را بخوانید |
| 429 / 503 یا timeout | با backoff وضعیت را بخوانید؛ برای retry فرمان همان کلید و بدنه را حفظ کنید |

## وضعیت Wizard

`GET /api/v1/merchant/onboarding/status`

- بدون بدنه و بدون `Idempotency-Key`.
- مجوز: `bnpl:merchant:participations:read:merchant`
- Workspace با دامنهٔ `ALL_OUTLETS`
- فقط در Build توسعه ثبت می‌شود.
- هیچ لینک، Checkout، قرارداد یا تعهد مالی ایجاد نمی‌کند. ارزیابی جاری Point همان بررسی تجاری/حقوقی صدور را به‌کار می‌گیرد و ممکن است مرجع نسخهٔ تأییدشدهٔ Merchant را طبق fence موجود تازه کند.
- حداکثر برای Point منتخب با لینک منتشرشدهٔ قابل استفاده، وضعیت مقصد تسویه را با RPC خواندنی FC مشاهده می‌کند. این پاسخ نه رزرو مقصد است، نه مجوز نهایی خرید مشتری.

فیلدهای تصمیم فرانت:

| فیلد | معنی |
| --- | --- |
| `current_stage` / `completed_stages` | گام جاری موردنیاز و مراحل تکمیل‌شده؛ `payment_link_published` مرحلهٔ انتشار تاریخی است |
| `onboarding_complete` | برای Point منتخب نشر واقعی قبلاً انجام شده؛ با انقضا، ابطال یا قطعی موقت سرویس به عقب برنمی‌گردد |
| `next_actions` | اقدام بعدی معتبر؛ `issue_payment_link` برای انتشار ابزار جدید با مجوز کافی |
| `blockers` | موانع موجود با کد ماشینی؛ موانع موقت به‌معنی ابطال مراحل تکمیل‌شده نیستند |
| `can_issue_preview_payment_link` | `false`؛ فرمان عمومی صدور لینک Point، لینک آزمایشی داخلی ایجاد نمی‌کند |
| `can_issue_payment_link` | امکان انتشار مجدد برای Point منتخب؛ نیازمند مجوز مدیریت لینک و شواهد تجاری/حقوقی معتبر؛ وابسته به دسترس‌پذیری FC نیست |
| `acceptance_points[].ever_activated` / `onboarding_complete` | سابقهٔ فعال‌سازی و انتشار همان Point، نه کل پذیرنده |
| `acceptance_points[].payment_links` | شمار ریشه‌های منطقی `prepared_count`، `published_count` و `usable_published_count` (نسخه‌های Rotate دوباره شمرده نمی‌شوند). لینک آمادهٔ داخلی هیچ‌گاه لینک منتشرشده محسوب نمی‌شود |
| `readiness.publication_commercial` | `ready`، `blocked` یا `unknown` برای مشاهدهٔ Point منتخب |
| `readiness.settlement_readiness` | `ready`، `not_ready`، `destination_changed`، `not_configured` یا `unknown`؛ `settlement_observed_at` در صورت دریافت مقصد معتبر (شناسه/نسخه مقصد در پاسخ نمایش داده نمی‌شود) |
| `purchase_available` / `new_commitment_allowed` / `readiness.operational_ready` | در زمان مشاهده، Point منتخب لینک قابل استفاده، شواهد تجاری/حقوقی جاری و مقصد تسویهٔ دقیق و معتبر دارد. تضمین اعتبار مشتری یا پذیرش Confirm نیست؛ سرور همه گیت‌ها را در مرز مالی دوباره بررسی می‌کند |
| `agreement_documents_access` | `available` یا `restricted` |

نمونه پس از فعال‌شدن Point وقتی انتشار لینک مجاز است اما هنوز لینک منتشرشده ندارد:

```json
{
  "current_stage": "payment_link_pending",
  "onboarding_complete": false,
  "can_issue_preview_payment_link": false,
  "can_issue_payment_link": true,
  "purchase_available": false,
  "new_commitment_allowed": false,
  "next_actions": ["issue_payment_link"],
  "blockers": [{"code": "POINT_PAYMENT_LINK_REQUIRED"}]
}
```

پس از انتشار، اگر Point هنوز فعال است، مرحله `onboarding_complete` است. در صورت ابطال همهٔ لینک‌ها، `usable_published_count=0` و در صورت مجوز انتشار، `issue_payment_link` برای جایگزینی ارائه می‌شود. در اختلال FC، `settlement_readiness=unknown` و امکان خرید جاری `false` است؛ `onboarding_complete` حفظ می‌شود. اگر خواننده مجوز مدیریت لینک ندارد، `can_issue_payment_link=false` است ولی وضعیت و آمادگی خرید لینک منتشرشده را مستقل از این مجوز می‌بیند.

نمونهٔ فیلدهای کلیدی پس از Seal:

```json
{
  "current_stage": "master_issuance_pending",
  "draft": {"id": "11111111-1111-4111-8111-111111111111", "revision": 2, "sales_channel_id": "social-channel-123", "sealed": true},
  "merchant_profile": {"id": "22222222-2222-4222-8222-222222222222", "status": "pending_review"},
  "can_issue_preview_payment_link": false,
  "can_issue_payment_link": false,
  "purchase_available": false,
  "new_commitment_allowed": false
}
```

| مرحله | گذار مجاز |
| --- | --- |
| `open_draft` / `select_sales_channel` / `seal_draft` | بازکردن Draft، ثبت کانال و سپس Seal با revision جاری |
| `profile_pending` / `master_issuance_pending` | انتظار، سپس بازخوانی وضعیت |
| `master_acceptance` / `annex_acceptance` | دانلود سند، رضایت صریح و ارسال فرمان پذیرش دقیق |
| `master_activation_pending` / `annex_activation_pending` | انتظار برای فعال‌سازی معتبر |
| `point_activation_pending` | ارسال `activate_point` فقط وقتی در `next_actions` آمده |
| `payment_link_pending` | در صورت `can_issue_payment_link=true` و وجود `issue_payment_link`، لینک Point را منتشر کنید |
| `onboarding_complete` | تکمیل تاریخی؛ لینک جاری و readiness می‌توانند تغییر کنند، در صورت نیاز لینک جایگزین را با مجوز معتبر منتشر کنید |

### فرمان‌های Draft و پذیرش سند

نمونهٔ انتخاب کانال:

```json
{"draft_id":"11111111-1111-4111-8111-111111111111","expected_revision":1,"sales_channel_id":"social-channel-123"}
```

بدنهٔ Seal همان `draft_id` و `expected_revision` از پاسخ آخر است و `sales_channel_id` ندارد.

- پذیرش Master: `POST /api/v1/merchant/master-agreements/{id}/accept`
- پذیرش Annex: `POST /api/v1/merchant/point-annexes/{id}/accept`

```json
{"accepted":true,"template_id":"33333333-3333-4333-8333-333333333333","template_version":1,"document_sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
```

### فعال‌سازی همان Point

`POST /api/v1/merchant/onboarding/points/{point_id}/activate`

- مجوز: `bnpl:merchant:participations:submit:merchant`
- Workspace سراسری
- `Idempotency-Key` دارای UUID

```json
{"expected_revision":0}
```

```json
{"point_id":"44444444-4444-4444-8444-444444444444","status":"active","revision":1}
```

این فرمان صدور لینک یا ثبت تعهد نیست. پس از پاسخ، وضعیت Wizard را دوباره بخوانید.

## صدور لینک منتشرشده Point

`POST /api/v1/merchant/payment/links`

- مجوز: `bnpl:merchantpaymentlinks:manage:merchant`
- Workspace با `ALL_OUTLETS`
- برای Point، `point_id` و `expected_activation_revision` بفرستید و `external_outlet_id` نفرستید.

```json
{"point_id":"44444444-4444-4444-8444-444444444444","expected_activation_revision":1}
```

پاسخ موفق شامل `id`، `root_link_id`، `point_id`، `activation_revision`، `preview_only: false`، `public_token` و `token_replayable_until` است. `external_outlet_id` در پاسخ Point غایب است. توکن را در فهرست یا تاریخچه ذخیره نکنید.

دکمهٔ صدور را فقط وقتی نشان دهید که Wizard مقدار `can_issue_payment_link=true` داده باشد. پس از پاسخ، فهرست لینک‌ها و Wizard را تازه کنید. انتشار به‌تنهایی آمادگی مالی یا واجدشرایط بودن مشتری را تضمین نمی‌کند.

## مدیریت لینک پرداخت

مسیرهای موجود Outlet تغییر نکرده‌اند. نوع لینک از وضعیت ذخیره‌شدهٔ سرور خوانده می‌شود. لینک Point فقط با Workspace سراسری دیده و مدیریت می‌شود. فهرست خالی `200` با `data: []` است.

توکن خام، هش توکن و دادهٔ مالی داخلی در فهرست، مشاهده و تاریخچه برنمی‌گردد.

### فهرست

`GET /api/v1/merchant/payment/links`

- مجوز خواندن: `bnpl:merchantpaymentlinks:read:merchant`
- Query اختیاری: `point_id`
- فیلتر `point_id` فقط با Workspace سراسری مجاز است.

نمونهٔ آیتم Point:

```json
{
  "id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
  "root_link_id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
  "external_merchant_id": "8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c",
  "point_id": "44444444-4444-4444-8444-444444444444",
  "activation_revision": 1,
  "preview_only": false,
  "purchase_channel": "payment_link",
  "version": 1,
  "status": "active",
  "lifecycle_usable": true,
  "valid_from": "2026-08-09T12:00:00Z",
  "created_at": "2026-08-09T12:00:00Z",
  "updated_at": "2026-08-09T12:00:00Z"
}
```

اقدام پیشنهادی: لینک Point منتشرشده را با وضعیت چرخهٔ واقعی آن نشان دهید. `preview_only=false` نوع انتشار است و `lifecycle_usable=true` مجوز مالی خرید نیست.

### مشاهده

`GET /api/v1/merchant/payment/links/{id}`

همان شکل آیتم فهرست را مستقیماً در `data` برمی‌گرداند. دسترسی پذیرندهٔ دیگر یا لینک خارج از دامنه نباید جزئیات لینک را نشان دهد.

### ابطال

`POST /api/v1/merchant/payment/links/{id}/revoke`

- مجوز مدیریت
- بدون بدنه
- تکرار ابطال همان `root_link_id`، `revoked_ids` و `revoked_at` قبلی را برمی‌گرداند.

```json
{
  "root_link_id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
  "revoked_ids": ["7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b"],
  "revoked_at": "2026-08-09T12:00:00Z"
}
```

پس از ابطال، خرید تازه از آن لینک شروع نمی‌شود. Checkoutهای Resolveشده ولی هنوز تأییدنشده نباید به تعهد مالی جدید برسند. اگر تأیید مالی قبلاً شروع شده باشد، بازیابی همان عملیات حفظ می‌شود. تاریخچه بعد از ابطال و تعلیق Point قابل خواندن است؛ نمایش تاریخچه مجوز خرید جدید نیست.

### چرخش

`POST /api/v1/merchant/payment/links/{id}/rotate`

- مجوز مدیریت
- `Idempotency-Key` الزامی
- بدنه اختیاری: `{"grace_period_seconds": 3600}`

چرخش توکن جدید می‌سازد، به همان Point و همان `activation_revision` می‌ماند، و سیاست تجاری/حقوقی/کانال/نسخهٔ فعال را دوباره بررسی می‌کند. لینک به Point یا مقصد دیگر منتقل نمی‌شود. `preview_only` حفظ می‌شود. تکرار همان کلید تا پایان پنجرهٔ تحویل همان توکن را برمی‌گرداند.

پاسخ موفق چرخش اول معمولاً `201` است؛ بازپخش همان کلید `200` با `replayed=true`. اگر Point تعلیق شده یا revision فعال عوض شده باشد، چرخش رد می‌شود.

مهلت چرخش همان سیاست مشترک لینک Outlet است. وقتی `grace_period_seconds` مثبت است، توکن قبلی تا پیش از `valid_until` در وضعیت `retiring` می‌ماند و برای Resolve و شروع Checkout معتبر قابل استفاده است. در لحظهٔ `valid_until` توکن قبلی دیگر قابل استفاده نیست. `grace_period_seconds: 0` توکن قبلی را بلافاصله از اعتبار خارج می‌کند. ابطال لینک در همین مهلت، توکن قبلی و توکن تازه را هر دو از Resolve عمومی خارج می‌کند. ادامهٔ Checkout از قبل ساخته‌شده با توکن تاریخی نشست انجام می‌شود.

### تاریخچه

`GET /api/v1/merchant/payment/links/{id}/history`

نسخه‌ها و وضعیت‌های چرخه را به‌صورت آرایه در `data` برمی‌گرداند. بعد از تعلیق Point هم برای مالک مجاز قابل خواندن است. توکن خام ندارد.

## Checkout خریدار با لینک منتشرشده

این مسیرها برای خریدار احرازشده است، نه پنل Merchant.

1. `GET /api/v1/payment/links/{token}` لینک منتشرشده را Resolve می‌کند. پاسخ Point دارای `preview_only: false` است و `external_outlet_id` ندارد. توکن فعال و توکن در مهلت چرخش، تا پیش از `valid_until`، هر دو Resolve می‌شوند.
2. `POST /api/v1/payment/links/{token}/checkout/sessions` با مبلغ، ارز و `Idempotency-Key` نشست می‌سازد. ساخت نشست جدید فقط با توکنی انجام می‌شود که در همان لحظه قابل استفاده باشد.
3. `GET /api/v1/payment/links/{token}/checkout/sessions/{session_token}` وضعیت، گزینه‌های اعتبار و پیشنهاد را می‌خواند.
4. `PUT /api/v1/payment/links/{token}/checkout/sessions/{session_token}/selection` طرح/نوع اعتبار را انتخاب می‌کند.
5. `POST /api/v1/payment/links/{token}/checkout/sessions/{session_token}/confirm` تأیید است.

پس از ساخت نشست، ادامه با توکن نشست هم ممکن است:

- `GET /api/v1/payment/links/checkout/sessions/{session_token}`
- `PUT /api/v1/payment/links/checkout/sessions/{session_token}/selection`
- `POST /api/v1/payment/links/checkout/sessions/{session_token}/confirm`

در GET مقدار `new_commitment_allowed` و صلاحیت پیشنهاد خریدار را برای نمایش دکمهٔ تأیید اولیه بخوانید؛ این مقادیر تضمین ثبت تعهد نیستند. تأیید دوباره همهٔ شواهد جاری و مقصد پین‌شده را بررسی می‌کند. اگر provider مشترک مالی پیکربندی نشده باشد، شروع تعهد جدید رد می‌شود. هیچ وضعیت یا نتیجهٔ مالی را از `preview_only` استنباط نکنید. `preview_only=false` صرفاً نوع انتشار است.

## شکست قطعی پیش‌پرداخت، Retry و لغو امن

اگر تأیید مالی قبلاً ثبت شده و Financial Core پیش‌پرداخت را به‌طور قطعی `failed` یا `canceled` بدون وصول اعلام کند:

- در مهلت معتبر قرارداد، Checkout به `open` برمی‌گردد و همان قرارداد `payment_pending` حفظ می‌شود. Claim مالی صاحب اعتبار باقی می‌ماند.
- اگر `retry_payment_available=true` و `next_action=retry_payment` است، با همان نشست، شناسهٔ نسل پیشنهاد و **کلید Idempotency جدید برای تلاش جدید** و فیلد `retry_payment_token` دریافتی از GET، Confirm کنید. مثال: `{"evaluation_generation":2,"retry_payment_token":"<توکن دریافتی>"}`. بازپخش همان Key، نسل و توکن تلاش جدید دیگری نمی‌سازد؛ تغییر توکن زیر همان Key تعارض است. پس از refresh همان فرمان را نگه دارید. URL فقط وقتی `payment_required=true` است قابل استفاده است.
- لینک باطل/تعلیق‌شده، مهلت گذشته یا شواهد مالی مبهم اجازهٔ Retry جدید نمی‌دهند؛ بازیابی فرمان قبلی محفوظ است.
- در صورت صرف‌نظر، `POST /api/v1/payment/links/checkout/sessions/{session_token}/cancel` یا مسیر nested متناظر را با JWT معتبر فراخوانی کنید. Backend مالکیت و همهٔ شواهد مالی را بررسی می‌کند؛ صرف timeout یا انقضای نشست مجوز لغو نیست.
- وضعیت `canceled` یا `expired` پایان مسیر است؛ `processing` یا ابهام مالی نیازمند بازخوانی/بازیابی همان عملیات است. وضعیت موفق تنها از سرور خوانده شود.

## مرز فروش شعبه‌دار

برای پذیرندهٔ دارای شعبه، گردش قبلی Participation و Payment Link مستقل است. مسیر فهرست شعبه‌ها `GET /api/v1/merchant/outlets` و شناسهٔ خارجی `outlet_id` است. در آن گردش `point_id` به جای Outlet استفاده نمی‌شود. Outlet، POS و Website نیز از قاعدهٔ مشترک Retry همان Checkout پس از شکست قطعی قابل‌تلاش و حفظ Claim مالی استفاده می‌کنند. OTP در POS و Website در صورت نیاز تازه گرفته می‌شود؛ Payment Link از احراز هویت JWT استفاده می‌کند.
