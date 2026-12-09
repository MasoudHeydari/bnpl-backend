# ممیزی نهایی معماری — فازهای ۱ تا ۶

> تصویر قبلی معماری است؛ برچسب‌های پاس آن برای نسخهٔ فعلی معتبر نیستند. پیوست جاری و [شواهد فاز ۶](phase-6-independent-review.fa.md) را بخوانید.

**تاریخ:** ۲۰۲۶-۱۲-۰۷  
**محدوده:** تحویل مهندسی تا فاز ۶ (بدون فاز ۷).  
**متن انگلیسی:** [`final-architecture-audit.md`](final-architecture-audit.md)

**نتیجه کلی:** **PASS** برای سطوح scoped BNPL. مسدودکننده‌های قابل رفع
دسته-۲ بسته شده‌اند. باقی‌مانده‌ها اندازه‌گیری محیطی یا cutover بیرونی/ops هستند.

## چک‌لیست

درستی مالی، Invariant دامنه، مرز تراکنش، همزمانی، Idempotency، امنیت
(شامل Rate Limit Resolve با Redis و Fail Closed)، یکپارچگی تاریخی، Recovery،
Clean Architecture، محدودیت DB، نشت منابع، Error Handling، Performance
(Policy Maker اندازه‌گیری‌شده؛ Soak HTTP بدون API زنده اندازه‌گیری نشده) —
همه **PASS** یا PASS با محدودیت محیطی مستند.

## اصلاحات این پاس

- رد `external.merchant.provider=noop` در production
- Rate Limit عمومی Resolve + اجبار Production برای enabled و cache غیر-noop
- ثبت تسک `merchant_payment_link_expiry` در ScheduledTasks
- اصلاح env Redis و Payment Link در compose Hamravesh
- جایگزینی Skipهای خالی credit_kinds

## باقی‌مانده

- **دسته-۲ BNPL:** هیچ نقص مسدودکنندهٔ باز
- **محیطی/ops:** Soak HTTP، پروفایل ۱M، cutover Redis/providers/grants
- **بیرونی:** RPCهای پیشنهادی Identity org و FC settlement؛ grants Gateway
- **فاز ۷:** تعریف نشده

## پیوست معماری اصلاحات فاز ۶

مسیر تایید و اجرای مالی همچنان از Checkout و Decision و Contract و Saga مشترک و Outbox تراکنشی می‌گذرد. منبع دقیق خرید با همان قفل ثابتِ تغییر وضعیت بررسی می‌شود. دسترسی به نتیجهٔ تاریخی از مجوز تعهد جدید مستقل است و نمای فروش به شاهد تکمیل واقعی تکیه دارد. دفترکل، درگاه، سازوکار وصول یا فاز تازه‌ای ایجاد نشده است. [شواهد جاری](phase-6-independent-review.fa.md) جایگزین برچسب‌های نتیجهٔ قبلی برای این نسخه است.
