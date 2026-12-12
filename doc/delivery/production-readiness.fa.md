# آمادگی Production — فازهای ۱ تا ۶

> **تصمیم فعلی: آمادهٔ تولید نیست.** چک‌لیست تاریخی پایین تأیید نسخهٔ اصلاحی نیست. [شواهد و موانع فعلی](phase-6-independent-review.fa.md).

**وضعیت:** تحویل مهندسی تا فاز ۶ برای سطوح مشخص‌شده **کامل** است. **ادعای
release تولیدی نیست**. Dual-read/backfill خارج از Scope است.

متن انگلیسی: [`production-readiness.md`](production-readiness.md).

همراهان: [`final-architecture-audit.fa.md`](final-architecture-audit.fa.md)،
[`performance-report.fa.md`](performance-report.fa.md)،
[`../integration/external-services-checklist.fa.md`](../integration/external-services-checklist.fa.md)،
[`roadmap-final-report.fa.md`](roadmap-final-report.fa.md).

## نقشه فازها

| فاز | موضوع | وضعیت |
| --- | --- | --- |
| ۱–۲ | اعتبار / اسکیما / APIهای اولیه | تحویل قبلی؛ بدون cutover تولیدی |
| ۳ | مشارکت فروشنده و توافق‌ها | کامل (مهندسی) |
| ۴ | کارمزد و تسویه | کامل (مهندسی) |
| ۵ | Checkout Session (online/POS) | کامل (مهندسی) |
| ۶ | لینک پرداخت + سخت‌سازی | کامل (مهندسی) |
| ۷+ | — | **شروع نشده** |

## چک‌لیست سخت‌سازی

- `make test-all` و race روی use-caseهای کلیدی الزامی است.
- Secrets: `.env.*` gitignore؛ پنل Darkoob برای Hamravesh؛ باینری‌ها در `build/bin/`.
- FC تنها Truth مالی؛ وابستگی‌های بیرونی fail-closed.
- Startup: noop برای task/messaging/logger/http/PDF/FC/customer/assessment/notification/**merchant** در prod رد می‌شود؛ `resolve_rate_limit.enabled` + cache غیر-noop در production اجباری است.
- Health: `/healthz/live` و `/healthz/ready`.
- Hamravesh: envهای Payment Link Rate Limit در compose هم‌راستا؛ فیلدهای Redis ACL اصلاح شده‌اند.
- Load: Policy Maker ۱۰k/۳۰k **اندازه‌گیری شد**؛ harnessهای HTTP لینک‌پرداخت / import / checkout آماده‌اند ولی بدون فرآیند BNPL زنده اجرا نشدند.

## لاگ تأیید (بستن roadmap)

| بررسی | نتیجه |
| --- | --- |
| Unit / Integration / `make test-all` | **PASS** (آخرین اجرا) |
| Race checkout / payment-link / settlement | **PASS** |
| Policy Maker smoke ۱۰k/۳۰k | **PASS** — خطای صفر |
| Bench پیش‌اعتبارسنجی import ۱۰۰۰ | **PASS** |
| رد Merchant noop در production | **PASS** |
| اجبار Rate Limit + Redis در production | **PASS** |
| Load HTTP | harness موجود؛ اجرا نشد |
| secrets | `.env.hamravesh` untracked |

## شکاف‌های باقی‌مانده

### نقص قابل رفع سمت BNPL (دسته-۲)

**هیچ مورد مسدودکنندهٔ باز برای بستن مهندسی وجود ندارد.**

### پیگیری محیطی / عملیاتی

1. Soak HTTP پس از بالا آمدن stack زنده.
2. اختیاری: پروفایل ۱M عضو روی سخت‌افزار کافی.
3. Cutover: Redis + فعال‌سازی Rate Limit، providerهای واقعی، grants Gateway، secrets Darkoob.

### وابستگی بیرونی / ops (دسته-۳)

1. RPCهای پیشنهادی Identity org و FC settlement تا زمان ship شدن تیم بیرونی.
2. Cutover و grants Gateway/Identity.
3. **عدم شروع فاز ۷** بدون دستور صریح.

### شاهد مهندسی محلی فاز ۶

نسخهٔ نهایی محلی ۱۳۴ رکورد E2E، هر دو بیلد، مجموعهٔ واحد و یکپارچه و آزمون‌های هدفمند Race و Redis واقعی را پاس کرد. این نتیجه جای پذیرش تولید نیست: سرویس‌های واقعی مالی/فروشنده/هویت، مرورگر، ingress و Redis محیط هدف، آزمون بار مداوم و استقرار هنوز تأیید نشده‌اند. [شواهد فاز ۶](phase-6-independent-review.fa.md).
