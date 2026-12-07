# گزارش نهایی نقشه راه — فازهای ۱ تا ۶

**وضعیت:** نقشه راه مهندسی شش‌فازی **بسته** شد. فاز هفتم تعریف نشده.
**Release تولیدی ادعا نشده است.**

متن انگلیسی: [`roadmap-final-report.md`](roadmap-final-report.md).

مرتبط: [`phase-6-final-audit.fa.md`](phase-6-final-audit.fa.md)،
[`final-architecture-audit.fa.md`](final-architecture-audit.fa.md)،
[`performance-report.fa.md`](performance-report.fa.md)،
[`production-readiness.fa.md`](production-readiness.fa.md)،
[`../integration/external-services-checklist.fa.md`](../integration/external-services-checklist.fa.md).

## دروازه Verification

| بررسی | نتیجه |
| --- | --- |
| Unit | **PASS** — ۳۲۴۷ تست |
| Integration | **PASS** — ۳۴۴۳ تست (۴ skip گوتنبرگ) |
| Race روی checkout / payment-link / settlement / config | **PASS** |
| Rate Limit Resolve عمومی | پیاده‌سازی شد؛ Production اجبار به enabled + Redis |
| تسک Expiry لینک پرداخت | در ScheduledTasks و Hamravesh/env سیم‌کشی شد |
| Policy Maker smoke 10k/30k rpm | اندازه‌گیری محلی (گزارش Performance) |
| Secrets | `.env.hamravesh` gitignore / untracked |

---

## ۱) قابلیت‌های کامل و تأییدشده BNPL

اعتبار و Scope، Eligibility فاز ۳، Fee/Commission/Settlement فاز ۴،
Checkout Session فاز ۵ (Preference/Selection، فریز Plan، OTP آنلاین/POS)،
Payment Link فاز ۶ (چرخش، Presence، Checkout با JWT، تکمیل خودکار پس از FC،
Expiry پس از Grace)، فریز Agreement، Rate Limit Resolve، و معماری Fail-Closed
بدون موفقیت مالی ساختگی.

---

## ۲) مشکلات باقی‌مانده سمت BNPL

**مشکل قابل رفع باز و مسدودکننده برای بستن مهندسی وجود ندارد.**

در همین پاس اصلاح شد: Rate Limit Resolve، اجبار Production برای enabled+Redis،
رد noop Merchant در Production، ثبت تسک `merchant_payment_link_expiry` در
ScheduledTasks (قبلاً فقط در yaml/registry بود)، اصلاح env Redis و Payment Link
در compose Hamravesh، نشت Token در Log، تست‌های Revoke، حذف Skipهای خالی
credit_kinds.

موارد محیطی/عملیاتی (نه نقص کد باز):

- Soak HTTP زنده برای payment-link / checkout / import در ۱۰k/۳۰k rpm
- آزمایش ۱ میلیون عضو Credit Group روی سخت‌افزار بزرگ‌تر
- داشبورد/SLO عملیاتی

---

## ۳) وابستگی‌های بیرونی و پیش‌نیاز Production

| تیم | نیاز | وضعیت BNPL | فعال‌سازی Prod |
| --- | --- | --- | --- |
| Identity | JWT زنده؛ RPC سازمان پیشنهادی | JWT wired؛ org=noop | Identity واقعی + grants |
| Merchant | Outlet + Presence | Interface + proto پیشنهادی + Fail Closed | `provider=grpc` |
| Financial Core | پرداخت/نتیجه/تسویه | Wired؛ RPC تسویه ممکن است unsupported | FC واقعی |
| Gateway | Auth، Permission، Header معتبر Resolve | Config آماده | Secret proof + grants |
| Frontend | Hosted OTP و UX لینک با JWT | Swagger/Docs | انتشار FE |

**Fail Closed:** نبود تعلق Presence، قطع Redis با Rate Limit روشن، noop در
Production، قطع FC → بدون موفقیت مالی ساختگی.

---

## صریحاً ادعا نمی‌شود

Cutover تولیدی، Dual-read/Backfill، فاز ۷، و اثبات Soak HTTP روی BNPL زنده
برای همه مسیرها.
