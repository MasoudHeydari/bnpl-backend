# فعال‌سازی BNPL پذیرندهٔ بدون شعبه

این راهنما برای پنل Merchant در **Build توسعهٔ BNPL** است. ثبت‌نام پایه، هویت پذیرنده و کانال‌های فروش از Merchant Service می‌آیند. Point یک نقطهٔ پذیرش BNPL است، نه Outlet. مرحلهٔ فعلی را از Backend بخوانید، نه از حافظهٔ مرورگر یا وضعیت Participation قدیمی.

## ترتیب درخواست‌ها

۱. هنگام ورود یا بازگشت به Wizard، `GET /api/v1/merchant/onboarding/status` را بزنید.
۲. اگر پیش‌نویس ندارد، با `POST /api/v1/merchant/onboarding-draft` آن را باز کنید؛ این درخواست بدنه ندارد.
۳. کانال منتخب را با `PUT /api/v1/merchant/onboarding-draft/channel` و شناسهٔ کانال معتبر Merchant ثبت کنید.
۴. پس از تأیید کاربر، `POST /api/v1/merchant/onboarding-draft/seal` را با آخرین revision بزنید. Seal پروفایل موجود را حفظ یا یک پروفایل `pending_review` ایجاد می‌کند؛ فروش، قرارداد، شعبه و Point ایجاد یا فعال نمی‌شوند.
۵. پس از هر فرمان یا بعد از خروج و ورود مجدد، وضعیت را دوباره از GET بخوانید. در وضعیت انتظار، فرانت API ادمین را صدا نزند.
۶. وقتی Master یا Annex صادر شده و منتظر پذیرش است، سند دقیق را از `GET /api/v1/merchant/agreements/{id}/document` بگیرید. فقط پس از رضایت صریح کاربر، مسیر پذیرش مربوط به همان سند را صدا بزنید.
۷. وقتی `next_actions` شامل `activate_point` شد، برای Point منتخب `POST /api/v1/merchant/onboarding/points/{point_id}/activate` را بزنید. Backend بعد از بررسی خودکار شواهد، فقط همان Point را فعال می‌کند. پس از پاسخ، وضعیت را دوباره بخوانید؛ فعال‌شدن Point هنوز به معنی آماده بودن لینک عمومی نیست.

### وضعیت Wizard

`GET /api/v1/merchant/onboarding/status` بدون بدنه و بدون Idempotency-Key است. فقط Merchant همان Workspace را می‌خواند، چیزی ایجاد نمی‌کند و از سرویس‌های بیرونی استعلام زنده نمی‌گیرد. مجوز `bnpl:merchant:participations:read:merchant` و Workspace معتبر با دامنهٔ `ALL_OUTLETS` لازم‌اند. هدرهای هویتی و Workspace را Gateway تأمین می‌کند، نه کد مرورگر. جزئیات Master و Annex فقط با مجوز `bnpl:agreements:read:merchant` نمایش داده می‌شوند. اگر `agreement_documents_access=restricted` است، مرحله ممکن است معلوم باشد، اما پنل نباید نبود metadata را به معنی صادرنشدن سند بگیرد.

پاسخ موفق `200` در envelope استاندارد `data` و `meta` با کد `MERCHANT_ONBOARDING_STATUS_RETURNED` است و با `Cache-Control: private, no-store` برمی‌گردد. در `data`، `current_stage` و `completed_stages` برای تصمیم فرانت‌اند، وضعیت Draft و پروفایل، Master و فهرست Point با صلاحیت‌ها و Annexهای مرتبط برای نمایش‌اند. برای حالت انتظار، `blockers` و `next_actions` را بخوانید. نبود مدرک آمادگی به معنی آماده‌بودن نیست؛ `can_issue_payment_link` در این مرحله false است.

نمونهٔ فیلدهای کلیدی پس از Seal (بخش‌هایی از `data`):

```json
{
  "current_stage": "master_issuance_pending",
  "draft": {"id": "11111111-1111-4111-8111-111111111111", "revision": 2, "sales_channel_id": "social-channel-123", "sealed": true},
  "merchant_profile": {"id": "22222222-2222-4222-8222-222222222222", "status": "pending_review"},
  "can_issue_payment_link": false
}
```

| مرحله | گذار مجاز |
| --- | --- |
| `open_draft` / `select_sales_channel` / `seal_draft` | بازکردن Draft، ثبت کانال و سپس Seal با revision جاری |
| `profile_pending` / `master_issuance_pending` | انتظار، سپس بازخوانی وضعیت؛ مجوز فروش صادر نشده |
| `master_acceptance` / `annex_acceptance` | دانلود سند، رضایت صریح و ارسال فرمان پذیرش دقیق |
| `master_activation_pending` / `annex_activation_pending` | انتظار برای فعال‌سازی معتبر؛ رسید پذیرش به معنی فعال‌شدن نیست |
| مرحلهٔ Point، صلاحیت یا آمادگی | علت را از `blockers` نمایش دهید؛ از وضعیت Outlet یا تأیید یک سند نتیجهٔ فروش نگیرید |

### فرمان‌ها و بازپخش

فرمان‌های Draft و پذیرش به `Idempotency-Key` با UUID معتبر و غیرصفر نیاز دارند. برای تکرار یک درخواست در timeout همان کلید و بدنه را بفرستید. در تعارض revision یا تصمیم تازه ابتدا وضعیت را دوباره بخوانید؛ فرمان تازه کلید تازه دارد. اگر Draft قبلاً Seal شده ولی وضعیت `profile_pending` است، همان Draft و revision را با یک کلید تازه دوباره Seal کنید تا پروفایل بازیابی شود. تکرار کلید قبلی همان رسید قبلی را بازمی‌گرداند.

نمونهٔ انتخاب کانال:

```json
{"draft_id":"11111111-1111-4111-8111-111111111111","expected_revision":1,"sales_channel_id":"social-channel-123"}
```

بدنهٔ Seal همان `draft_id` و `expected_revision` از پاسخ آخر است و `sales_channel_id` ندارد. موفقیت هر دو `200` است؛ پاسخ Draft شامل `id`، `revision`، `sales_channel_id` در صورت انتخاب و `sealed` است.

- پذیرش Master: `POST /api/v1/merchant/master-agreements/{id}/accept`
- پذیرش Annex: `POST /api/v1/merchant/point-annexes/{id}/accept`

بدنهٔ هر دو از خود سند خوانده می‌شود؛ شناسه و هش زیر صرفاً نمونه‌اند:

```json
{"accepted":true,"template_id":"33333333-3333-4333-8333-333333333333","template_version":1,"document_sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
```

موفقیت `200` و حاوی رسید با `command_id`، `agreement_id`، `template_id`، `template_version`، `document_sha256` و `acknowledged_at` است. فقط طرف تأییدشدهٔ قرارداد و دارای مجوز پذیرش می‌تواند آن را بپذیرد.

| HTTP | رفتار |
| --- | --- |
| 400 | ورودی یا کلید نامعتبر؛ بدون اصلاح تکرار نکنید. |
| 401 | نشست معتبر نیست؛ دوباره وارد شوید. |
| 403 | مجوز یا Workspace کافی نیست؛ retry خودکار نکنید. |
| 404 | منبع در دامنهٔ پذیرنده نیست، Draft هنوز وجود ندارد یا route در Build مورد استفاده فراهم نیست؛ GET وضعیت مختص Dev است. |
| 409 | تعارض revision، idempotency یا وضعیت؛ پاسخ وضعیت تازه را دریافت کنید. |
| 429 / 503 یا timeout | با backoff دوباره وضعیت را بخوانید؛ برای retry فرمان همان کلید و بدنه را حفظ کنید. |

کد خطا را از `code` و جزئیات را از `details` بخوانید؛ متن ترجمه‌شده معیار تصمیم ماشینی نیست. قرارداد کامل DTOها و Error Envelope در Swagger است.

### فعال‌سازی خودکار همان Point

`POST /api/v1/merchant/onboarding/points/{point_id}/activate` با Workspace سراسری، مجوز `bnpl:merchant:participations:submit:merchant` و `Idempotency-Key` دارای UUID. شناسه و revision را از همان Point منتخب در وضعیت Wizard بگیرید. نمونهٔ بدنه برای اولین تغییر چرخه:

```json
{"expected_revision":0}
```

خروجی `200` با کد `MERCHANT_ONBOARDING_POINT_ACTIVATED` نمونهٔ زیر را در `data` برمی‌گرداند:

```json
{"point_id":"44444444-4444-4444-8444-444444444444","status":"active","revision":1}
```

برای تکرار همین فرمان، همان کلید و بدنه را بفرستید؛ بعد با GET وضعیت جاری را بخوانید. `403` یعنی مجوز یا Workspace کافی نیست، `404` یعنی Point در دامنهٔ این پذیرنده نیست، `409` یعنی revision یا شواهد قرارداد/طرح پذیرفتنی نیستند، و `503` یعنی تأمین مدرک از وابستگی در حال حاضر ممکن نیست. این فرمان نه صدور لینک است و نه ثبت تعهد یا پرداخت. پس از فعال‌شدن Point، مرحلهٔ `payment_link_pending` و `can_issue_payment_link=false` انتظار می‌رود تا مسیر Checkout عمومی آماده شود.

## مرز فروش و پنل ادمین

در وضعیت فعلی، صدور و حاکم‌شدن Master/Annex، تأیید صلاحیت و شرایط تجاری، قواعد مستقل دارند. فعال‌شدن Point پس از تأییدهای موجود و بررسی مدارک، خودکار است و تأیید جداگانهٔ اپراتور برای Point ندارد. فرانت Merchant این تصمیم‌ها را از طرف اپراتور یا سیستم جعل نمی‌کند. لینک عمومی Point هنوز منتشر نمی‌شود و آمادگی مالی از وجود قرارداد یا پروفایل استنباط نمی‌شود. نتیجهٔ پرداخت فقط از Financial Core معتبر است.

برای پذیرندهٔ دارای شعبه، گردش قبلی Participation و Payment Link مستقل و بدون تغییر است. مسیر واقعی فهرست شعبه‌ها `GET /api/v1/merchant/outlets` و شناسهٔ خارجی در پاسخ آن `outlet_id` است. در این گردش `point_id` به جای Outlet استفاده نمی‌شود.

### قرارداد HTTP خرید بدون شعبه (Point)

مسیرهای Payment Link موجود مشترک‌اند؛ مسیرهای شعبه‌ای تغییر نکرده‌اند.

- درخواست `POST /api/v1/merchant/payment/links` برای Point از `point_id` و
  `expected_activation_revision` استفاده می‌کند و نباید `external_outlet_id`
  داشته باشد. BNPL مالکیت و Workspace را از نشست معتبر بررسی می‌کند. پاسخ
  موفق دارای `point_id` و `activation_revision` است و شناسهٔ شعبه ندارد.
- `GET /api/v1/payment/links/{token}` فقط لینک واقعاً منتشرشده را Resolve
  می‌کند. در پاسخ Point، `external_outlet_id` غایب است؛ لینک داخلی قابل Resolve نیست.
- برای ایجاد Checkout از POST فعلی، مبلغ، ارز و `Idempotency-Key` استفاده
  کنید. GET مالک و PUT انتخاب اعتبار، همان توکن Checkout را می‌گیرند.
  مسیر ادامهٔ پرداخت همچنان با توکن Checkout و نشست همان خریدار کار می‌کند.
- برای POST تأیید Point، همان `evaluation_generation` نمایش‌داده‌شده و یک
  `Idempotency-Key` ثابت برای تکرار همان درخواست لازم‌اند. Point، نسخهٔ
  انتشار، نوع اعتبار انتخاب‌شده و مقصد تسویه از رکوردهای BNPL خوانده می‌شوند.
- پذیرش دستور مالی و وضعیت نهایی پرداخت یکی نیستند. پس از ابطال لینک یا
  تعلیق Point، خرید تازه پذیرفته نمی‌شود؛ خریدار پابرجا می‌تواند وضعیت خرید
  پذیرفته‌شدهٔ قبلی خودش را بخواند یا همان فرمان را بازیابی کند.

**لینک Point در وضعیت پیش‌نمایش:** پاسخ صدور و Resolve دارای
`preview_only: true` است. لینک صادر می‌شود و ساخت Checkout و ارزیابی
غیرمتعهدکننده مجاز است، ولی `new_commitment_allowed` در پاسخ Checkout
برابر `false` است. فرانت متن «خرید هنوز فعال نیست» نشان دهد، دکمهٔ تأیید
نهایی را فعال نکند و این وضعیت را پرداخت موفق یا در حال پردازش نمایش ندهد.

با نبود مرجع معتبر دامنه/بازیابی Position و مسیر اجرای تسویه، درخواست
تأیید جدید پیش از ایجاد قرارداد، تأیید مالی یا درخواست به FC با `503`
رد می‌شود. بازیابی خرید قبلاً پذیرفته‌شده و مسیر قدیمی Outlet تحت تأثیر
این محدودیت نیستند.
