# ممیزی فاز ۶: لینک پرداخت فروشنده و سخت‌سازی Production

> این سند سابقهٔ تصمیم‌ها و مبنای بازبینی است. وضعیت فعلی در [گزارش مستقل فاز ۶](../delivery/phase-6-independent-review.fa.md) و [معماری فعلی](payment-link.fa.md) آمده است.

**وضعیت: کامل (COMPLETE)** — تحویل مهندسی. پاسخ‌های قفل‌شده Q1–Q4 در نسخه
انگلیسی معتبرند. فاز ۷ را شروع نکنید. بدون release تولیدی.

## خلاصه Scope (قفل‌شده از فازهای قبل)

- لینک پرداخت یک دامنه BNPL است (نه Merchant Service).
- از موتور Checkout Session فاز ۵ دوباره استفاده می‌شود (بدون Parallel checkout).
- کانال همیشه `payment_link` است و از لایه `server/link` می‌آید.
- در جریان مشتری: Terminal/API key لازم نیست، تلفن فروشنده لازم نیست، و ورود مشتری با **Login عادی BNPL** است (نه OTP مخصوص Checkout).
- بعد از موفقیت Authoritative مالی (FC)، Checkout **خودکار کامل می‌شود** و “Merchant Verify جعلی” نداریم.
- نسخه‌ها در `merchant_payment_links` خود-ارجاع دارند و History جدا نداریم (مگر اثبات نیاز).
- Grace دوره Rotate از Config می‌آید (پیشنهادی: ۳۶۰۰ ثانیه).
- Dual-read/backfill و Release تولیدی نداریم.
- Financial Core تنها Truth مالی است.

## قابلیت‌های قابل‌استفاده (Reusable)

### چرخش اعتبار Terminal (Rotation Pattern)

کد موجود در `merchantterminaluc.UseCase.Rotate` یک الگوی سخت‌گیرانه دارد:
تأمین Idempotency-Key، محاسبه fingerprint بر اساس grace، قفل‌کردن رکوردهای لازم داخل یک Tx، و نگهداری history در همان جدول با وضعیت‌های `active/retiring/retired` + delivery جدول برای Replay/Show-once.

این الگو برای Rotation توکن لینک پرداخت هم مناسب است.

### Checkout Session فاز ۵

FC success → `verify_pending` و سپس Merchant Verify → `verified_by_merchant`.
برای Payment Link، نیاز قفل‌شده این است که Merchant Verify انجام نشود.

نکته مهم: constraint دیتابیس برای `verified_by_merchant` می‌گوید `merchant_verified_terminal_id` باید **حتماً غیر-null** باشد.
پس Auto-complete بدون “evidence” از Terminal با وضعیت فعلی ساده نیست.

### مدل Presence در BNPL

BNPL جدول مجزای `merchant_presence` ندارد.
Presence به شکل `merchant_outlets.presences` ذخیره می‌شود (enum: `PHYSICAL` یا `VIRTUAL`).
این همان چیزی است که Merchant Reference در `OutletReference.presences` می‌دهد.

## شکاف‌های واقعی نسبت به Flow ۱۲ مرحله‌ای (نماینده)

فاصله اصلی از اینجاست:
1) هنوز در کد/اسکیما چیزی به اسم `merchant_payment_links` و endpointهای مربوط به صدور/Rotate/Revoke وجود ندارد.
2) Hosted tokenهای فعلی Checkout OTP-محور و unauth هستند؛ برای Payment Link نیاز به مسیر authenticated (بدون OTP) داریم.
3) Auto-complete بدون Merchant Verify به constraint ترمینال در `checkout_sessions` برخورد می‌کند.
4) روشن نیست Merchant بعد از FC success چطور “کامل شدن” را دریافت کند:
   - هم‌اکنون Polling وضعیت شریک از طریق terminal credential است، ولی spec برای Payment Link می‌گوید customer flow بدون terminal است.
   - احتمالاً باید از lifecycle events (Kafka/outbox) یا یک API جدید برای merchant استفاده شود.

## تصمیم‌های Blocking (فقط سوالات واقعاً مسدودکننده)

1. **Auto-completion و `verified_by_merchant`**
   - چون constraint دیتابیس نیاز به `merchant_verified_terminal_id` دارد، باید تصمیم بگیریم:
     - Terminal evidence را برای Payment Link “synthetic/selected” بدهیم،
     - یا status/DB را برای Payment Link completion جدا کنیم (پیشنهاد: status جدید مخصوص Payment Link).

2. **Binding هویت Presence**
   - spec از `merchant_presence_id` صحبت می‌کند، ولی دامنه فعلی فقط `merchant_outlets.presences` (enum) دارد.
   - باید تصمیم بگیریم Payment Link به `merchant_outlet_id + PHYSICAL|VIRTUAL` bind شود یا نیاز به یک هویت پایدار دیگر از Merchant Service داریم (که فعلاً در proto موجود نیست).

3. **قرارداد “تحویل/اطلاع به Merchant”**
   - چون Merchant Verify برای Payment Link حذف می‌شود، باید تصمیم بگیریم Merchant fulfillment با چه مکانیسمی outcome را می‌فهمد:
     - lifecycle events موجود (Kafka) یا
     - یک API جدید gateway-auth شده برای merchant.

4. **مسیر API مشتریِ authenticated برای Payment Link**
   - routes فعلی برای `/api/v1/checkout-sessions/:token` unauth و OTP-based هستند.
   - باید تصمیم بگیریم endpoint جدید در کدام namespace باشد تا از تعارض route جلوگیری شود و بدون OTP با internal `Start/Confirm` کار کند.

