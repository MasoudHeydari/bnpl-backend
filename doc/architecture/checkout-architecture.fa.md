# معماری Checkout (فاز ۵) — خلاصه فارسی

> فاز ۶ برای لینک پرداخت مسیر ادامه با توکن خرید و احراز هویت افزوده است؛ OTP و تأیید پذیرنده در Online/POS برقرار است. [معماری لینک پرداخت](payment-link.fa.md).

**وضعیت:** پیاده‌سازی فاز ۵ **کامل (COMPLETE)** است.

نسخه انگلیسی: [`checkout-architecture.md`](checkout-architecture.md).  
Audit: [`checkout-phase5-audit.fa.md`](checkout-phase5-audit.fa.md).  
گزارش تحویل: [`../delivery/phase-5-checkout.fa.md`](../delivery/phase-5-checkout.fa.md).  
یکپارچه‌سازی پذیرنده: [`../integration/partner-checkout.md`](../integration/partner-checkout.md).

## تصمیم‌های قفل‌شده (Q1–Q4)

| # | موضوع | پاسخ قفل |
| --- | --- | --- |
| Q1 | چند FinancingPlan برای یک CreditKind | **ج** — لیست مرتب `financing_plan_codes`؛ اولین Plan فعال و واجد شرایط |
| Q2 | مرجع گیت Merchant | **بله** — Eligibility فاز ۳؛ Toggle قدیمی حذف شد |
| Q3 | احراز هویت مشتری online/POS | **ب** — شماره + OTP؛ Login معمولی فقط برای `payment_link` (فاز ۶) |
| Q4 | منبع Channel و دامنه POS | **الف** — `channel` روی Terminal؛ POS داخل Checkout Session |

صدور `payment_link` مربوط به **فاز ۶** است و شروع نشده.

## جریان هدف

1. Partner Create با Terminal Auth؛ `purchase_channel` از کانال ترمینال
   (`online`|`pos`)؛ برای POS نگاشت `external_pos_gps_id`.
2. PUT پذیرنده فقط **PreferredCreditKind** (پیش‌فرض UI) — بدون Decision/Offer.
3. مشتری در Hosted Checkout احراز هویت می‌شود (شماره + OTP برای online/POS).
4. GET گزینه‌های CreditKind را با مبلغ باقی‌مانده/spendable نشان می‌دهد.
5. `PUT .../selection` انتخاب مشتری ⇒ Resolve Policy + FinancingPlan مرتب،
   Eligibility فاز ۳ و قرارداد همکاری مؤثر؛ ساخت Decision/Offer با فریز Plan.
6. OTP سپس Confirm؛ Confirm دوباره Gate، Admission و Eligibility/Agreement روی
   Plan منجمد را چک می‌کند؛ سپس Saga تأیید.
7. Contract به‌صورت `payment_pending`؛ فعال‌سازی فقط با نتیجه معتبر FC.
   Fee/کمیسیون/تسویه از `financing_plan_code` منجمد استفاده می‌کنند.

## چرخه عمر و انتقال وضعیت

```text
open → confirming → processing → verify_pending → completed
```

وضعیت‌های پایانی: `canceled`، `expired`، `unavailable`. Generation با انتخاب
دوبارهٔ CreditKind متفاوت افزایش می‌یابد؛ Preference پذیرنده Generation را
عوض نمی‌کند. فعال‌سازی قرارداد فقط پس از نتیجهٔ معتبر FC.

## Preference در برابر Selection

- `preferred_credit_kind`: فقط پیش‌فرض UI (Partner).
- `selected_credit_kind`: انتخاب مشتری ⇒ Decision/Offer.
- Preference گزینه‌ها را محدود نمی‌کند و Offer نمی‌سازد.

## حل FinancingPlan

Policy لیست مرتب کد Plan می‌دهد؛ اولین Plan فعال، مجاز برای Merchant/Channel و
سازگار با مبلغ انتخاب می‌شود و نسخهٔ دقیق روی Allocation/Contract منجمد می‌شود.
هویت Plan دیگر از تعداد قسط مشتق نمی‌شود.

## یکپارچه‌سازی‌ها

- **Merchant:** Partner API با Terminal؛ Inquiry + Verify مرجع Fulfillment.
  مسیر مستقیم `checkout-decisions` حذف شده است.
- **Frontend Hosted:** GET → `PUT .../selection` → OTP → Confirm.
  `POST .../start` حذف شده است.
- **FC:** `payment_pending` قبل از Redirect؛ فعال‌سازی فقط با Event معتبر.
  صدور Payment Link = فاز ۶.

## منسوخ / حذف‌شده در فاز ۵

- `OfferPreparationMode` و ساخت Offer قبل از انتخاب مشتری.
- `POST .../start`.
- `POST /checkout-decisions` و `.../contracts`.
- Admin Toggle قدیمی CreditKind پذیرنده.
- مشتق‌سازی هویت Plan از تعداد قسط در Origination.

## تصمیم‌های بازبینی مستقل

**P5-01: پذیرش ریسک.** پس از اتصال مالک شماره با Customer Reference و پیش از OTP، نمایش محدود مانده اعتبار طبق تصمیم مالک محصول برقرار است. فروشنده هم توکن Checkout را دارد و می‌تواند همین سطح فعلی Hosted را ببیند. اتصال مشتری، مجوز خرید نیست؛ اطلاعات جدید نمایش داده نمی‌شود. Payment Link همچنان احراز عادی مشتری را می‌خواهد.

**P5-07: تعویق.** اگر مهلت تأیید فروشنده برای خرید مالی موفق تمام شود، وضعیت ممکن است تا نتیجهٔ معتبر مالی در `cancellation_pending` بماند؛ نه لغو، نه استرداد و نه آزادسازی اعتبار انجام نشده است. این مسیر مجوز تأیید دیررس نیست. لغو، Refund مستقل و ارسال Recovery جدیدِ فاز ۴ همچنان معوق هستند.

نمایش پیش‌نمایش، انتخاب و پیشنهاد قبلی از کد و نسخهٔ واقعی طرح، تعداد اقساط و الزام پرداخت اولیه استفاده می‌کند؛ انتشار نسخهٔ تازه تاریخچه را عوض نمی‌کند. رد مخصوص یک محصول در نبود منع عمومی مانع انتخاب محصول دیگر نیست. پیش‌نمایش راهنماست؛ پذیرش قطعی در مرز ایجاد تعهد و نتیجهٔ معتبر Financial Core جداگانه تعیین می‌شوند.

## اجرای پایدار فرمان مالی Point

- شناسه فرمان، Operation، Fingerprint و ورودی تغییرناپذیر پیش از ارسال ثبت
  می‌شوند. Claim و ثبت Dispatch در تراکنش کوتاه و RPC بیرون تراکنش انجام می‌شود.
- وجود Lease معتبر به معنی «در حال پردازش» است؛ درخواست تکراری منتظر نمی‌ماند
  و RPC تازه نمی‌فرستد. فرانت در صورت خطای معنایی in-progress، همان تأیید
  قبلی را بازیابی می‌کند؛ خرید یا PaymentAttempt تازه نمی‌سازد.
- مسیر معمول Replay موفق و Lease فعال یک خواندن قفل‌شده دارد. ارسال نخست
  چهار دستور SQL و بازیابی پس از انقضای Lease سه دستور دارد؛ تطبیق نتیجه
  دو دستور دارد. این تعداد بدون احتساب کنترل تراکنش، رقابت استثنایی INSERT
  و Queryهای دامنه است و به مدت Lease وابسته نیست.
- Exact Replay فقط با همان هویت و ورودی انجام می‌شود. در عملیات تسویه بدون
  تضمین Replay، نتیجه مبهم پایدار می‌ماند و خودکار ارسال مجدد نمی‌شود.
- Generation و LeaseToken مالک اجرا را مشخص می‌کنند. شواهد معتبر دیررس با
  هویت کامل فرمان و تاریخچه Dispatch تطبیق داده می‌شوند. موفقیت کامل و
  سازگار می‌تواند فرمان را نهایی کند؛ پاسخ ناقص یا متعارض Worker قدیمی
  Lease جدید را پاک نمی‌کند. شناسه مالی و زمان معتبر شناسایی به‌صورت
  مستقل نگهداری می‌شوند، ولی شواهد ناقص موفقیت محسوب نمی‌شوند. Replay
  Metadata وارد نتیجه مالی نمی‌شود و تعارض واقعی برای پیگیری محفوظ می‌ماند.
- شکست قطعی پیش‌پرداخت Point، تنها در نبود شواهد وصول یا Entitlement،
  قرارداد قبلی را خاتمه می‌دهد. خریدار می‌تواند Checkout جدیدی آغاز کند؛
  تأیید و تلاش پرداخت قبلی قابل استفاده مجدد نیستند. نتیجهٔ نامعلوم
  معلق می‌ماند. موفقیت معتبر دیرهنگام برای تلاش خاتمه‌یافته ثبت و وارد
  Reconciliation می‌شود، نه اینکه نادیده گرفته شود یا خریدی تازه بسازد.
- این تغییرات مسیر مستقل تأیید مالی Point یا ارسال خودکار تسویه را فعال نمی‌کنند.
