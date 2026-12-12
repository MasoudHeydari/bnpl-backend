# فاز ۵ — Audit معماری Checkout (خلاصه فارسی)

**وضعیت تحویل اولیه** — Q1=ج، Q2=بله، Q3=ب، Q4=الف قفل‌اند.

نسخه کامل انگلیسی با مسیر دقیق فایل‌ها:
[`checkout-phase5-audit.md`](checkout-phase5-audit.md).
معماری زنده: [`checkout-architecture.fa.md`](checkout-architecture.fa.md).
گزارش تحویل: [`../delivery/phase-5-checkout.fa.md`](../delivery/phase-5-checkout.fa.md).
مبنا: `HEAD = d7ffa36c Phase 4`؛ foundation commit `d0ad85eb Phase 5`.

## وضعیت تاریخی تحویل

برای نتیجه فعلی یافته‌ها به [گزارش اصلاحات بازبینی مستقل](../delivery/phase-5-independent-review.fa.md) مراجعه کنید.

- **انجام‌شده:** فریز `financing_plan_code` برای Fee/کمیسیون/تسویه؛ حذف
  `OfferPreparationMode`؛ Confirm دوباره Eligibility فاز ۳ و قرارداد همکاری را
  چک می‌کند؛ `PUT .../selection` مشتری؛ Preference فقط از Partner؛ POS داخل
  Checkout Session؛ حذف `POST /checkout-decisions` و `.../contracts`؛ حذف Toggle
  قدیمی CreditKind؛ حذف `POST .../start`؛ حفظ OTP برای online/POS؛ به‌روزرسانی
  Swagger/`doc/api.md`/مستندات Partner و Frontend.
- ~~باقی‌مانده قبلی~~ (انجام شد): جایگزینی سطح checkout با `financing_plan`؛ حذف
  Toggle؛ حذف APIهای مستقیم POS؛ بازتولید Swagger.
- **خارج از فاز ۵:** صدور `payment_link` (فاز ۶ — شروع نشده).

## تصمیم‌های قطعی (دوباره پرسیده نمی‌شوند)

- PUT پذیرنده باقی می‌ماند ولی فقط **PreferredCreditKind** است؛ با
  **SelectedCreditKind** مشتری یکی نیست و گزینه‌ای را محدود نمی‌کند.
- Offer/Decision قبل از انتخاب نهایی مشتری ساخته نمی‌شود؛ `OfferPreparationMode` حذف شد.
- Channel ∈ {`online`, `pos`, `payment_link`} و فقط از Context مورد اعتماد سرور.
- FC مرجع مالی؛ `payment_pending` قبل از Redirect؛ فعال‌سازی فقط با Event معتبر FC.
- FinancingPlan فاز ۲ منبع تعداد قسط/پیش‌پرداخت/Schedule؛ نسخه دقیق Plan روی Decision/Offer/Contract منجمد شود.
- نبود Policy الزامی `customer_financing_fee` برای خرید جدید ⇒ Fail Closed.
- انتشار عمومی نداشته‌ایم ⇒ حذف مدل/API منسوخ، بدون Dual-read/Backfill.

## Gapهای اصلی — بسته / خط‌خورده

1. ~~**Preference و Selection یکی‌اند**~~ → جدا شدند؛ API انتخاب مشتری اضافه شد.
2. ~~**Offer از پیش ساخته می‌شود**~~ → فقط پس از `PUT .../selection`.
3. ~~**Checkout از FinancingPlan استفاده نمی‌کند**~~ → Resolve از لیست مرتب Policy.
4. ~~**هویت Plan از تعداد قسط مشتق می‌شود**~~ → فریز کد/نسخه واقعی؛ مشتق از Count در Origination حذف شد.
5. ~~**گیت‌های Merchant اعمال نمی‌شوند**~~ → Eligibility فاز ۳ + Agreement در Create/Confirm.
6. ~~**Channel قابل اعتماد نیست**~~ → از Terminal؛ POS در Session؛ `payment_link` فقط فاز ۶.
7. **Fee مشتری Fail-closed** (از فاز ۴) — حفظ شد.
8. کمیسیون/تسویه از کد Plan منجمد — انجام شد؛ پیش‌اعتبارسنجی زودتر در Confirm اختیاری است (§7 انگلیسی).
9. ~~**داده UI گزینه‌ها**~~ → `credit_options` با مبلغ/spendable و registry.

## سؤال‌های مسدودکننده — LOCKED

1. **چند FinancingPlan معتبر برای یک CreditKind؟** **LOCKED = ج (C)**
2. **مرجع گیت Merchant؟** **LOCKED = بله (yes)** — Toggle قدیمی حذف شد.
3. **احراز هویت مشتری online/POS؟** **LOCKED = ب (B)** — شماره + OTP؛ Login معمولی فقط `payment_link` فاز ۶.
4. **منبع Channel و دامنه POS؟** **LOCKED = الف (A)** — `channel` روی Terminal؛ POS در Checkout Session.
