# تحویل فاز ۶ — لینک پرداخت فروشنده و سخت‌سازی Production

> تحویل اولیه برای حفظ سابقه است. وضعیت و آمار آن شاهد نسخهٔ اصلاح‌شده نیست. [گزارش جاری فاز ۶](phase-6-independent-review.fa.md).

**وضعیت:** فاز ۶ **کامل** است. بدون دستور صریح فاز ۷ را شروع نکنید. هنوز
release تولیدی نیست.

متن انگلیسی: [`phase-6-payment-links.md`](phase-6-payment-links.md).

معماری: [`../architecture/payment-link.fa.md`](../architecture/payment-link.fa.md).

آمادگی Production (همه فازها): [`production-readiness.fa.md`](production-readiness.fa.md).

چک‌لیست سرویس‌های بیرونی:
[`../integration/external-services-checklist.fa.md`](../integration/external-services-checklist.fa.md).

## تصمیم‌های قفل‌شده

Q1=B تکمیل خودکار، Q2=B Presence پایدار، Q3=A+B رویداد + `list_sales` فیلتر
SQL، Q4=A API مشتری زیر `/api/v1/payment/links/{token}/...` با Login عادی.

## پیاده‌سازی خلاصه

صدور/چرخش/ابطال لینک، Resolve عمومی، Checkout تو‌در‌تو بدون OTP، تکمیل خودکار
بعد از FC، فیلتر `purchase_channel` در SQL برای فروش‌ها، swagger مدیریت فروشنده.

## نتایج تست (بستن فاز ۶)

| بررسی | نتیجه |
| --- | --- |
| `make test` (unit) | **PASS** — ۳۲۳۲ تست، ۳ skip |
| `make test-integration` (docker) | **PASS** — ۳۴۲۸ تست، ۶ skip |
| `make test-all` | **PASS** |
| race روی `checkoutsessionuc` / `merchantpaymentlinkuc` / `merchantsettlementuc` | **PASS** (با تگ‌های `go_json nomsgpack development`) |

Harness resolve لینک پرداخت موجود است ولی روی محیط زنده اجرا نشد (بدون
token/env) — محدودیت شناخته‌شده.

## محدودیت‌های شناخته‌شده

بدون cutover تولیدی. اهداف کامل load برای resolve لینک پرداخت و import گروهی
اعتبار اثبات نشده‌اند؛ harness حداقلی در `scripts/test/payment-link-load/`.
`.env.hamravesh` باید gitignore و untracked بماند.
