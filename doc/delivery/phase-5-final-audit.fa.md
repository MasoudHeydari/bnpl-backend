# ممیزی نهایی فاز ۵ — Checkout

گزارش کامل انگلیسی: [`phase-5-final-audit.md`](phase-5-final-audit.md).

**تاریخ:** ۲۰۲۶-۱۲-۰۷  
**نتیجه کلی:** اینوریانت‌های Checkout فاز ۵ عمدتاً **PASS** هستند. دو **GAP** باقی‌مانده: متد داخلی `Start` (بدون HTTP) و دو تست Skip مربوط به preview قدیمی Partner.

## جدول خلاصه

| # | مورد | نتیجه |
| --- | --- | --- |
| 1 | Preferred جدا از Selected | **PASS** |
| 2 | بدون Offer قبل از انتخاب مشتری | **PASS** |
| 3 | Offer قدیمی بعد از تغییر انتخاب Confirm نمی‌شود (generation) | **PASS** |
| 4 | FinancingPlan قطعی از `financing_plan_codes` (خطای فنی fail-closed) | **PASS** |
| 5 | Freeze نسخه طرح / کارمزد مشتری / کمیسیون / توافق | **PASS** (توافق در Confirm دوباره چک می‌شود؛ `agreement_id` روی allocation ذخیره نمی‌شود) |
| 6 | Eligibility + ظرفیت ضمانت در Create و Confirm | **PASS** |
| 7 | نشت حقایق اعتبار مشتری به API پذیرنده | **PASS** |
| 8 | حفظ Phone + OTP برای online/POS | **PASS** |
| 9 | `purchase_channel` جعل‌نشدنی (از ترمینال) | **PASS** |
| 10 | Race: Select↔Confirm، Suspend↔Confirm، به‌روزرسانی Policy | **PASS** |
| 11 | FC تنها مرجع مالی | **PASS** |
| 12 | مسیرهای با/بدون upfront | **PASS** |
| 13 | تغییر Policy قراردادهای تاریخی را بازنویسی نمی‌کند | **PASS** |
| 14 | حذف کامل مسیرهای منسوخ | **GAP** (HTTP و StartExternal حذف شده؛ `UseCase.Start` داخلی مانده) |

## کاهش تعداد تست (فاز ۴ → ۵)

- فاز ۴: واحد ~۳۲۳۲؛ `make test-all` ≈ ۳۴۵۱  
- فاز ۵: واحد ۳۲۰۰؛ integration ۳۳۹۶  
- حذف عمدی: تست‌های `checkout-decisions`، قرارداد مستقیم، و admin credit-kind (~۱۵ تست)  
- قبلاً ۷ Skip خالی برای `StartExternal` پوشش را ضعیف کرده بود → در این ممیزی با `SelectSelection_*` جایگزین شد  
- ۲ Skip برای preview `credit_kinds` در Partner Create هنوز باقی است (GAP کم‌اهمیت)

## اصلاحات اعمال‌شده (بدون commit)

- پیام Confirm: «call selection first»
- به‌روزرسانی کامنت‌های کهنه Phase 4
- ۶ تست جدید برای `SelectSelection` + حذف Skipهای خالی StartExternal
- سخت‌گیری assertion در تست preference روی session در حال confirming

## شکاف‌های باقی‌مانده

1. حذف کامل `UseCase.Start` پس از مهاجرت helperهای unit/e2e  
2. جایگزینی Skipهای preview Partner با تست Hosted `credit_options`
