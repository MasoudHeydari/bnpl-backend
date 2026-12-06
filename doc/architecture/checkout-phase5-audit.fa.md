# فاز ۵ — Audit معماری Checkout (خلاصه فارسی)

نسخه کامل انگلیسی با مسیر دقیق فایل‌ها:
[`checkout-phase5-audit.md`](checkout-phase5-audit.md). این سند هیچ کدی را تغییر نمی‌دهد.
مبنا: `HEAD = d7ffa36c Phase 4`.

## تصمیم‌های قطعی (دوباره پرسیده نمی‌شوند)

- PUT پذیرنده باقی می‌ماند ولی فقط **PreferredCreditKind** است؛ با
  **SelectedCreditKind** مشتری یکی نیست و گزینه‌ای را محدود نمی‌کند.
- Offer/Decision قبل از انتخاب نهایی مشتری ساخته نمی‌شود؛ `OfferPreparationMode` حذف می‌شود.
- Channel ∈ {`online`, `pos`, `payment_link`} و فقط از Context مورد اعتماد سرور.
- FC مرجع مالی؛ `payment_pending` قبل از Redirect؛ فعال‌سازی فقط با Event معتبر FC.
- FinancingPlan فاز ۲ منبع تعداد قسط/پیش‌پرداخت/Schedule؛ نسخه دقیق Plan روی Decision/Offer/Contract منجمد شود.
- نبود Policy الزامی `customer_financing_fee` برای خرید جدید ⇒ Fail Closed.
- انتشار عمومی نداشته‌ایم ⇒ حذف مدل/API منسوخ، بدون Dual-read/Backfill.

## قابلیت‌های قابل استفاده مجدد

ماشین وضعیت Session، Generation fencing و Decisionهای immutable،
`ReplaceCreditKindAndInvalidateEvaluation` (برای انتخاب مشتری بازتعریف شود)،
Preview خواندنی هر CreditKind (`credit_kinds_preview.go`)، `purchasegate` (تعلیق در Create و Confirm از قبل چک می‌شود)،
محاسبه spendable در `customercredituc`، چک ضمانت سازمانی، `decisionuc.Create`،
Saga تأیید/Recovery، کل مسیر FC (payment_pending، PaymentAttempt، Kafka result، Reconciliation)،
Pin کردن Quote کمیسیون، و `finalize_schedule.go` که Fee ذخیره‌شده را دوباره محاسبه نمی‌کند.

## Gapهای اصلی

1. **Preference و Selection یکی‌اند:** `checkout_sessions.credit_kind` را فقط Merchant می‌نویسد؛ API انتخاب مشتری وجود ندارد و START بدون انتخاب Merchant جلو نمی‌رود.
2. **Offer از پیش ساخته می‌شود:** `on_create` داخل PUT پذیرنده و `on_start` در START.
3. **Checkout از FinancingPlan استفاده نمی‌کند:** شرایط داخل پیکربندی Policy (`installment_count` فقط ۱/۳/۴) و Schedule در Evaluatorهای v1/v2/v3 هاردکد است؛ Plan پنج‌قسطی قابل فروش نیست؛ هیچ جدولی نسخه Plan را ذخیره نمی‌کند.
4. **هویت Plan از تعداد قسط مشتق می‌شود:** `FinancingPlanCodeForInstallmentCount` کد `pay_in_4` می‌سازد در حالی که کد واقعی مثل `pay_in_4_upfront` است ⇒ شرط‌های Plan-محور Fee/کمیسیون/تسویه هرگز Match نمی‌شوند. فقط Plan چهارقسطی Requestable است.
5. **گیت‌های Merchant اعمال نمی‌شوند:** Checkout فقط Toggle قدیمی `merchant_credit_kind_eligibilities` را چک می‌کند؛ Eligibility فاز ۳ (Plan و Channel) و قرارداد همکاری مؤثر چک نمی‌شوند.
6. **Channel قابل اعتماد نیست:** Partner همیشه `online` هاردکد؛ `checkout_sessions` و `contracts` ستون Channel ندارند؛ Terminal کانال ندارد؛ POS از `POST /checkout-decisions` با `purchase_context` ارسالی Client انجام می‌شود؛ `payment_link` در `PurchaseContext` پشتیبانی نمی‌شود.
7. **Fee مشتری Fail-closed شد (باقی‌مانده فاز ۴):** نبود Policy برای خرید جدید خطا می‌دهد؛ نرخ صفر فقط با Policy صریح.
8. **کمیسیون/تسویه:** نبود Policy فقط بعد از موفقیت پرداخت FC (هنگام Activation) کشف می‌شود.
9. **داده UI گزینه‌ها:** Preview مبلغ باقی‌مانده/spendable ندارد و لیست CreditKind هاردکد است.

## تغییرات مدل/جدول (خلاصه)

- `checkout_sessions`: افزودن `purchase_channel`، `preferred_credit_kind`، تغییر نام `credit_kind` به `selected_credit_kind`، حذف `offer_preparation_mode`.
- `merchant_outlets`: حذف `offer_preparation_mode`.
- `checkout_decision_allocations`: افزودن `credit_kind`، `financing_plan_id`، `financing_plan_version_id`، `financing_plan_code`، `initial_payment_required`؛ افزودن `payment_link` به Check.
- `contracts`: افزودن `purchase_channel`، `financing_plan_version_id`، `credit_kind`.
- جداول کمیسیون/تسویه: افزودن `financing_plan_version_id`.
- پیکربندی Policy checkout: جایگزینی `installment_count`/`initial_payment_required` با کد Plan (یا لیست مرتب) و Schedule Builder عمومی بر اساس `FinancingSchedule`.
- بسته به پاسخ سؤال‌ها: `merchant_terminals.channel`، Flagهای Admin روی `financing_plans`، حذف `merchant_credit_kind_eligibilities`.

## تغییرات API

- **حفظ با معنای جدید:** `PUT /api/v1/partner/checkout-sessions/{checkout_session_id}/credit-kind` فقط Preference را ذخیره می‌کند (بدون Generation، بدون Offer).
- **جدید:** `PUT /api/v1/checkout-sessions/{token}/selection` برای انتخاب نهایی مشتری ⇒ ساخت Decision/Offer.
- **تغییر:** GET میزبان لیست `credit_options` با مبالغ، `default_credit_kind` (Preference در صورت معتبر بودن) و Offer فقط پس از انتخاب؛ `repayment_plan` (`pay_in_N`) با شیء `financing_plan` جایگزین شود؛ پاسخ Create پذیرنده Offer و Preview اعتبار ندارد.
- **حذف:** `POST .../start`، API تنظیم OfferPreparationMode، (بسته به سؤال‌ها) مسیرهای Admin `credit-kinds`، `POST /checkout-decisions` و `.../contracts`، و مسیر OTP.

## مسیرهای منسوخ قابل حذف

`OfferPreparationMode` در همه لایه‌ها، ساخت Offer در مسیر Merchant و START،
`RepaymentPlanKind` و نگاشت‌های تعداد قسط ⇒ هویت، قاعده هاردکد Pay-in-4،
لیست‌های هاردکد CreditKind، شرایط Inline در Policy، `EffectiveCreditKind`،
مسیر بی‌Route `Start/Get` داخلی، (احتمالاً) کاتالوگ Compiled قدیمی Checkout،
Toggle قدیمی CreditKind پذیرنده و APIهای مستقیم POS.

## سؤال‌های واقعاً مسدودکننده

1. **چند FinancingPlan معتبر برای یک CreditKind — کدام انتخاب شود؟**
   الف) Policy دقیقاً یک Plan نام می‌برد؛ ب) مشتری در مرحله دوم Plan را انتخاب می‌کند؛
   ج) لیست مرتب Plan در Policy و انتخاب اولین Plan فعال، مجاز برای Merchant/Channel و سازگار با مبلغ.
   پیشنهاد: **ج** (الف حالت تک‌عضوی ج است).
2. **مرجع گیت Merchant:** آیا Eligibility فاز ۳ (Plan + Channel) مرجع باشد و Toggle قدیمی حذف شود؟ در این صورت «ماهانه» هم نیاز به Eligibility تأییدشده Plan برای هر Merchant دارد. پیشنهاد: بله.
3. **احراز هویت مشتری در online/POS:** الف) ورود معمول BNPL (Gateway، `x-auth-mobile-number` ⇒ CRS) و حذف شماره اجباری Merchant و OTP اختصاصی Checkout برای همه کانال‌ها؛ ب) حفظ شماره + OTP برای online/POS. پیشنهاد: **الف** (و تصمیم درباره Step-up در Confirm).
4. **منبع قابل اعتماد Channel و دامنه POS:** الف) افزودن `channel` به Terminal هنگام Provision و استخراج Channel از Terminal احرازشده (POS با `external_pos_gps_id` و نگاشت موجود Outlet)؛ ب) Channel در Body با اعتبارسنجی Presence. همچنین آیا POS در فاز ۵ به Checkout Session منتقل شود تا APIهای مستقیم حذف شوند؟ پیشنهاد: **الف** و بله.
