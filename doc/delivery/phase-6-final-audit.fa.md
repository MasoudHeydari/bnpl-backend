# ممیزی نهایی فاز ۶ — لینک پرداخت فروشنده (سورس + تست)

> ممیزی پیش از اصلاح مستقل است؛ رأی آن برای نامزد فعلی جایگزین [گزارش اصلاحات فاز ۶](phase-6-independent-review.fa.md) نیست.

**تاریخ:** ۲۰۲۶-۰۳-۰۷  
**محدوده:** فقط تحویل فاز ۶ لینک پرداخت (بدون فاز ۷).  
**ورودی‌ها:** `doc/delivery/phase-6-payment-links.md`، `doc/architecture/payment-link.md`،
`tmp/07_PHASE_6_PAYMENT_LINKS_AND_HARDENING.fa.md`، و کوئری graphify مربوط به
rotate/revoke/expire/grace/presence/completed/automatic/agreement.  
**گیت:** در این ممیزی commit ساخته نشد. `.env.hamravesh` untracked می‌ماند.

نسخه انگلیسی: [`phase-6-final-audit.md`](phase-6-final-audit.md).

## نتیجه

| # | مورد چک‌لیست | نتیجه |
| --- | --- | --- |
| 1 | چرخه عمر + تاریخچه چرخش (self-ref، حفظ نسخه‌ها) | **PASS** |
| 2 | Grace + انقضا (پیکربندی + اعتبارسنجی در زمان استفاده، نه فقط job) | **PASS** |
| 3 | Rotate/Revoke هم‌زمان | **PASS** (تست اضافه شد) |
| 4 | محدودیت یک نسخه جاری برای هر root | **PASS** |
| 5 | Presence قابل انتساب به merchant+outlet (fail-closed) | **PASS** |
| 6 | جداسازی دامنه / مجوز | **PASS** |
| 7 | عدم لاگ شدن توکن در log/trace/telemetry | **PASS** (FAIL رفع شد) |
| 8 | بدون terminal/API key/OTP در مسیر مشتری لینک پرداخت | **PASS** |
| 9 | تکمیل خودکار فقط بعد از FC معتبر | **PASS** |
| 10 | بدون تأیید جعلی فروشنده | **PASS** |
| 11 | مسیرهای با پیش‌پرداخت و بدون پیش‌پرداخت | **PASS** |
| 12 | فریز نسخه Agreement + FinancingPlan | **PASS** |
| 13 | Confirm نمی‌تواند بی‌صدا شرایط مالی پیشنهاد را عوض کند | **PASS** |
| 14 | بدون رگرسیون online/POS (`verify_pending` → تأیید فروشنده) | **PASS** |

**جمع‌بندی:** بعد از اصلاحات محدود به فاز ۶ زیر، **PASS**.

## شواهد خلاصه

1. **تاریخچه نسخه‌ها:** جدول `merchant_payment_links` با `root_link_id` / `previous_link_id`؛ Rotate ردیف قبلی را نگه می‌دارد.
2. **Grace:** `IsAcceptableAt` در resolve؛ `ExpireDue` برای worker؛ پیکربندی grace در config.
3. **هم‌زمانی:** قفل نسخه در Tx؛ تست‌های concurrent برای rotate و revoke.
4. **یک active:** ایندکس یکتای جزئی `uq_merchant_payment_links_active_root`.
5. **Presence:** `AdmitPaymentLinkCreate` با `BelongsTo` fail-closed.
6. **مجوز:** permissionهای merchant panel + چک مالکیت UC + مالکیت session مشتری.
7. **توکن:** قبلاً فقط `cs_` redact می‌شد؛ اکنون `mpl_` هم redact می‌شود و hardening header روی مسیرهای لینک پرداخت اعمال شده است.
8. **بدون OTP/terminal:** `ConfirmPaymentLink` بدون OTP؛ JWT مشتری.
9–10. **FC → automatic complete**؛ نه `VerifyByMerchant`.
11. **Confirm فاز ۵** برای upfront / no-upfront مشترک است.
12–13. فریز agreement/plan روی contract؛ mismatch → `reconfirm_required`.
14. کانال غیر `payment_link` همچنان `verify_pending`.

## اصلاحات این ممیزی

| اصلاح | فایل‌ها |
| --- | --- |
| Redact توکن `mpl_` در sanitize مسیر/Referer | `middleware/path_sanitize.go` (+ تست) |
| `Cache-Control: no-store` و `Referrer-Policy: no-referrer` برای لینک پرداخت | `hosted_hardening.go`، `paymentlinkrs/resource.go` |
| پوشش تست Revoke (چرخه عمر، مالکیت، concurrency) | `merchantpaymentlinkuc/revoke_test.go` |

## محدودیت‌های شناخته‌شده (FAIL فاز ۶ نیستند)

- بدون انتشار production / dual-read / backfill.
- rate-limit محصولی برای resolve عمومی هنوز نیست.
- بار پایدار resolve لینک پرداخت در سطح ۱۰k/۳۰k rpm اثبات نشده؛ فقط harness حداقلی موجود است.
