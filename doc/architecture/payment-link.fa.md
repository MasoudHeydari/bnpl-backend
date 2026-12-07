# معماری لینک پرداخت (فاز ۶)

**وضعیت:** پیاده‌سازی فاز ۶ **کامل** است. بدون دستور صریح، فاز ۷ را شروع نکنید.
هنوز release تولیدی نداریم.

متن انگلیسی: [`payment-link.md`](payment-link.md).

ممیزی (پاسخ‌های قفل‌شده): [`payment-link-phase6-audit.md`](payment-link-phase6-audit.md).

تحویل: [`../delivery/phase-6-payment-links.md`](../delivery/phase-6-payment-links.md).

## تصمیم‌های قفل‌شده (Q1–Q4)

| # | موضوع | قفل |
| --- | --- | --- |
| Q1 | تکمیل خودکار بعد از موفقیت FC | **B** — وضعیت `completed` با `completion_method=automatic`؛ بدون `verify_pending` / Verify جعلی |
| Q2 | اتصال Presence | **B** — هویت پایدار Presence (`external_presence_id`) با projection محلی |
| Q3 | مشاهده تکمیل برای فروشنده | **A+B** — رویدادهای Kafka/outbox + `GET /merchant/sales?purchase_channel=payment_link` |
| Q4 | شکل API مشتری | **A** — `/api/v1/payment/links/{token}/...` با JWT عادی BNPL؛ بدون OTP چک‌اوت |

## معماری

لینک پرداخت دامنه **BNPL** است. توکن عمومی show-once به Presence شعبه وصل
می‌شود و موتور Checkout Session فاز ۵ با `purchase_channel=payment_link` از
لایه سرور (نه body کلاینت) دوباره استفاده می‌شود.

## چرخه عمر

`active` → (rotate) `retiring` در grace → `retired`؛ یا `revoked` برای کل زنجیره.
مسیر موفق چک‌اوت لینک پرداخت: `open → confirming → processing → completed (automatic)`.

## چرخش (Rotation)

الگوی Terminal: `Idempotency-Key`، fingerprint بر اساس grace، قفل در Tx،
`public_token` فقط در پاسخ صدور/replay. Resolve عمومی `active` و `retiring`
داخل grace را می‌پذیرد.

## امنیت

بدون Terminal/API key و بدون تلفن فروشنده روی مسیر مشتری. مدیریت فروشنده با
permissionهای `bnpl:merchantpaymentlinks:*`. Resolve فقط نمایش فروشنده/presence
است و حقایق اعتبار مشتری را برنمی‌گرداند. کانال فقط سمت سرور فریز می‌شود.

## نکات یکپارچه‌سازی فروشنده و فرانت

فروشنده لینک را می‌سازد، توکن را فوری ذخیره می‌کند، و تکمیل را از رویدادها یا
`list_sales` فیلترشده می‌بیند. فرانت Resolve عمومی، Login عادی، ساخت Session،
انتخاب و Confirm را روی مسیر payment-link انجام می‌دهد و UI مربوط به
merchant-verify ندارد.

## محدودیت‌های شناخته‌شده

بدون release تولیدی. اهداف کامل load (import گروهی ۱k و ۱۰k/۳۰k rpm پایدار)
برای resolve لینک پرداخت اثبات نشده‌اند؛ فقط harness حداقلی در
`scripts/test/payment-link-load/` موجود است.

Rate limit برای Resolve عمومی از طریق `cache.Cache.Increment` (ADR 0010) و
`usecases.merchant_payment_link.resolve_rate_limit` پیاده شده است: کلید اصلی
اثرانگشت SHA-256 توکن (توکن خام در Redis key نیست)، کلید ثانویه اختیاری فقط با
هدر اثبات‌شدهٔ Envoy، خطای Redis با `CACHE_PROVIDER=redis` به صورت fail-closed
(`503`)، و `noop` در production با enabled رد می‌شود (در Resolve هم `503`).
عبور از سقف → `TOO_MANY_REQUESTS` / HTTP 429 با `retry_after_seconds`. سقف‌های
SLO عملیاتی هنوز عدد ظرفیت اثبات‌شده نیستند.
