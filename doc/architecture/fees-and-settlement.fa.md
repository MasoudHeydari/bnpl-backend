# فاز ۴ — کمیسیون پذیرنده، کارمزد مشتری و تسویه

**فاز ۴: APPROVED IN REDUCED SCOPE.** خرید، کمیسیون، کارمزد تأمین مالی و تسویهٔ عادی در دامنه‌اند. قراردادها و آزمون واقعی Financial Core همچنان شرط انتشارند. شروع لغو قرارداد فعال، Refund مستقل، ارسال Recovery جدید و برگشت تعهد به تعویق افتاده‌اند. نتایج تاریخی معتبر و تکرار دقیق لغوهای قبلی برقرارند. کارگر تسویه پرداخت عادی و نتایج قبلی را پردازش می‌کند، اما Recovery را فقط برای عملیات قبلاً Claim‌شده تطبیق می‌دهد. شرح قابلیت‌های معوق در ادامه، سابقهٔ طراحی است نه قابلیت فعال. [تصمیم نهایی فاز ۴](../delivery/phase-4-independent-review.fa.md#تصمیم-نهایی-دامنه).

خلاصه فارسی تصمیم‌های قفل‌شده. متن انگلیسی کامل و قراردادها:
[`fees-and-settlement.md`](fees-and-settlement.md)،
[`merchant-settlement-contract.md`](../integration/financial-core/merchant-settlement-contract.md).

## استقلال مفاهیم

| موضوع | پرداخت‌کننده | مبنا | Policy |
| --- | --- | --- | --- |
| کمیسیون پذیرنده | پذیرنده → BNPL | **کل مبلغ خرید** (شامل Upfront) | `merchant_commission` |
| کارمزد قسط مشتری | مشتری → BNPL | **فقط اصل تأمین‌مالی‌شده همان قسط** | `customer_financing_fee` |
| تسویه پذیرنده | برنامه BNPL → اجرای FC | **خالص** = خرید − کمیسیون | `merchant_settlement` |

کانال‌ها در کد: `online`، `pos` (معادل in_person محصول)، `payment_link`.

کارمزد مشتری نباید اعتبار یا entitlement پذیرنده را افزایش دهد.
کمیسیون پذیرنده وارد مطالبات مشتری نمی‌شود.

## Option A (قرارداد پیشنهادی به FC)

- `merchant_payable_amount_minor` = ناخالص خرید
- `merchant_transaction_fee_amount_minor` = کمیسیون
- خالص تسویه = ناخالص − کمیسیون

FC هنگام اجرای Settlement نباید دوباره از مبلغ خالص کمیسیون کم کند.
ثبت حسابداری کمیسیون در Ledger با Financial Core است.

**Gate تولید:** تا تأیید Option A، ارسال کمیسیون غیرصفر به آداپتور زنده
مسدود است. این محدودیت نرخ و Quote تثبیت‌شده را تغییر نمی‌دهد. کمیسیون صفر
فقط با Policy صریح و معتبر محاسبه و مانند سایر Quoteها ثبت می‌شود.

## مبنای تاریخ تسویه

مبنای محاسبه: `PaidAt` معتبر از FC در خرید دارای پرداخت اولیه، و `recognized_at` ثابت از FC در خرید بدون پرداخت اولیه. نبود زمان معتبر خرید بدون پرداخت اولیه، نتیجه را حل‌نشده نگه می‌دارد.

- ایجاد Checkout یا Contract در `payment_pending` مبنا نیست.
- زمان Retry، دریافت Kafka، یا ثبت دیرهنگام Event تاریخ خرید را عوض نمی‌کند.
- تاریخ مؤثر پایدار و قابل بازیابی است (`activation_recognized_at`).
- تقویم شمسی با `pkg/core/calendar/jalali` و Clock، مکان `Asia/Tehran`.
- مثال: خرید موفق در هر روز آبان → با Policy فعلی سررسید پنجم آذر.

Settlement تا تحقق شروط معتبر تکمیل خرید و پذیرندگی اجرا نمی‌شود.

## تعطیلات رسمی

فعلاً دخالت ندارند. اگر پنجم ماه تعطیل باشد همان پنجم سررسید می‌ماند؛
Task در همان موعد شروع می‌کند و در صورت ناتوانی FC طبق Lifecycle/Retry ادامه
می‌دهد. تاریخ سررسید ≠ تاریخ اجرای واقعی پرداخت.

Policy برای آینده می‌تواند `business_day_adjustment` بگیرد
(`none` | `next` | `previous`)؛ فقط رفتار `none` پیاده شده است.

## جداول

- `merchant_commission_quotes` برای شرایط و شواهد تثبیت‌شده
- `merchant_commissions`
- `merchant_settlement_plans`
- `merchant_settlement_installments`

کارمزد مشتری روی `installment_charges` با نوع `bnpl_fee` می‌ماند.
جدول اختصاصی تنظیمات هر Policy ساخته نشده است.

## Lifecycle

1. در Decision، کارمزد مشتری روی پیش‌نویس هر قسط ثبت می‌شود.
2. هم‌زمان با ایجاد Contract، کمیسیون و قواعد زمان‌بندی تسویه، با مرجع
   Agreement و نسخهٔ Policy، تثبیت می‌شوند. نبود Policy معتبر مانع ثبت است.
3. پس از تأیید مالی، تاریخ سررسیدها از زمان معتبر و قواعد تثبیت‌شده محاسبه
   می‌شود؛ Policy جاری دوباره انتخاب نمی‌شود. سهم صفر به FC ارسال نمی‌شود.
4. Worker پیش از تماس مالی، هویت و مبلغ دستور را تثبیت می‌کند. Claim با
   نسل مستقل و Reconciliation با موعد جدا کنترل می‌شوند. پذیرش درخواست،
   Timeout یا وضعیت نامشخص به معنی پرداخت موفق نیست.
5. اصلاح ناشی از Refund با سابقهٔ پایدار و نرخ اولیه ثبت می‌شود؛ نتیجهٔ
   قطعی Recovery به شواهد authoritative همان دستور وابسته است.

[موارد نیازمند هماهنگی Financial Core](../coordination/financial-core/README.md)
جدا از شواهد آزمون داخلی است. قرارداد پیشنهادی به معنی پشتیبانی عملیاتی نیست.

## Cancellation و Refund

اصل: برنامه اولیه و تاریخچه مالی بازنویسی یا حذف نمی‌شوند.

**لغو قبل از تسویه:** اگر Execution موفق/نامشخص نباشد، Entitlement مطابق FC
اصلاح/Reverse می‌شود؛ Plan و اقساط پرداخت‌نشده لغو می‌شوند؛ تاریخچه حفظ
می‌شود؛ دستور تسویه جدید صادر نمی‌شود.

**Refund جزئی قبل از تسویه کامل:** مبلغ ناخالص باقی‌مانده؛ کمیسیون با
**نرخ اولیه** روی مبلغ باقی‌مانده (تجمعی برای جلوگیری از Rounding بیش‌ازحد)؛
تعهدات پرداخت‌نشده Adjust می‌شوند؛ مبالغ اولیه قابل بازیابی‌اند.

**Refund بعد از تسویه جزئی/کامل:** Installment موفق به unpaid برنمی‌گردد و
مبلغ تاریخی‌اش عوض نمی‌شود. اگر پرداخت قبلی از خالص اصلاح‌شده بیشتر باشد،
تعهد Recoverable ثبت می‌شود؛ بازیابی واقعی با FC است. بدون قرارداد معتبر FC،
برداشت خودکار از پذیرنده یا کسر از تسویه‌های خریدهای دیگر انجام نمی‌شود.
BNPL Ledger موازی نمی‌سازد.

**عملیات در جریان:** دستور متعارض صادر نمی‌شود؛ ابتدا وضعیت authoritative
تعیین می‌شود؛ سپس Adjustment.

### بازیابی دستور و تفکیک وضعیت تجاری

- رکورد پایدار `sent` هویت و محتوای دستور را پیش از RPC حفظ می‌کند. نتیجهٔ نامعلوم یا پاسخ عادی `NotFound` دلیل قطعی ثبت‌نشدن نیست. ارسال مجدد فقط با شاهد منفی حصاردار برای همان کلید یا تضمین تکرار امن همان کلید و محتوا معتبر است. در غیر این صورت، تطبیق و ارجاع عملیاتی بدون حذف بدهی ادامه می‌یابد.
- تسویهٔ خالصِ صفر، کمیسیون و برنامهٔ تثبیت‌شده را در تراکنش فعال‌سازی ثبت می‌کند. تکمیل پس از ثبت برنامه است؛ نه RPC با مبلغ صفر و نه زمان موفقیت ساختگی ساخته می‌شود.
- لغو تجاری قرارداد سابقهٔ پرداخت را تغییر نمی‌دهد. ماندهٔ بدهی، اقساط در نوبت، دستور نامعین، پرداخت قطعی و بازیابی جدا هستند. شکست قطعی یک دستور، خود بدهی را حذف نمی‌کند.
- پردازش نتیجهٔ قطعی قدیمی باید ممکن بماند، اما وضعیت نامعلوم یا موفقیت بازیابی پیشین به‌خودی‌خود مجوز دستور برگشت جدید نیست. قرارداد [FC-005](../coordination/financial-core/README.md#fc-005) و [FC-008](../coordination/financial-core/README.md#fc-008) در انتظار تأیید است.

## کارمزد مشتری

- از `installment_charges` موجود.
- مبنا فقط Principal همان قسط؛ Upfront خارج از تأمین مالی مشمول نیست.
- نبود Policy کارمزد مشتری برای خرید جدید Fail Closed است؛ نرخ صفر فقط با Policy صریح. بازپرداخت از `installment_charges` ذخیره‌شده استفاده می‌کند.
- مستقل از کمیسیون پذیرنده؛ exposure و merchant entitlement را زیاد نمی‌کند.

## بازپرداخت BusinessPartner

- Debtor همچنان Customer؛ Payer خود BusinessPartner؛ Actor اپراتور سازمان.
- مشاهده و پرداخت تعهدات مرتبط با همان Partner.
- رابطه تاریخی Contract↔Partner↔Guarantee حفظ می‌شود؛ خاتمه عضویت/انقضای
  ضمانت مانع پرداخت تعهدات قبلی نیست و اعتبار منقضی را زنده نمی‌کند.
- از جریان Repayment و PaymentAttempt موجود استفاده می‌شود.
- تا پشتیبانی FC از `payer_type=business_partner`، تلاش پرداخت پس از ثبت
  Attempt با Fail Closed (بدون موفقیت مالی ساختگی) برمی‌گردد.

### API

| Method | Path | Permission |
| --- | --- | --- |
| GET | `/api/v1/admin/business/partners/{id}/obligations` | `bnpl:businesspartners:read:any` |
| GET | `/api/v1/business/partners/{id}/obligations` | `bnpl:obligations:read:businesspartner` |
| POST | `/api/v1/business/partners/{id}/contracts/{contract_id}/installments/{installment_id}/pay` | `bnpl:payments:start:businesspartner` |

لیست خالی → HTTP 200 با `[]`.

## API خواندن کمیسیون و تسویه

مجوز، برنامه، اقساط و خلاصهٔ Refund/Recovery در یک Snapshot خواندنی
خوانده می‌شوند. مبالغ اولیه در فیلدهای اصلی می‌مانند؛
`revised_financial_terms` ارقام اصلاح‌شده را جدا نشان می‌دهد و `recovery`
مبالغ درخواست‌شده، پذیرفته‌شده، موفق قطعی و مانده را تفکیک می‌کند.
مبلغ پذیرفته‌شده ممکن است شامل مبلغ موفق هم باشد و با آن جمع نمی‌شود.

| سطح | مسیر | Permission |
| --- | --- | --- |
| Admin | `GET .../admin/contracts/{id}/merchant-commission` | `bnpl:merchantcommissions:read:any` |
| Admin | `GET .../admin/contracts/{id}/merchant-settlement-plan` | `bnpl:merchantsettlements:read:any` |
| Merchant | `GET .../merchant/contracts/{id}/commission` | `bnpl:merchantcommissions:read:merchant` |
| Merchant | `GET .../merchant/contracts/{id}/settlement-plan` | `bnpl:merchantsettlements:read:merchant` |

خروجی پاسخ Plan مقدار `contract_status` و شیء `payout` را در همان snapshot
فقط‌خواندنی جداگانه ارائه می‌کند: پرداخت قطعی، مبلغ در نوبت، مبلغ دستورهای
نامعین و ماندهٔ قابل پرداخت خارج از این دو دسته. `status` همچنان وضعیت
برنامهٔ تسویه است. دستور بازیابی ثبت‌نشده برای ارسال، پرداخت درخواستی یا
پذیرفته‌شده نیست؛ پذیرش به‌تنهایی از ماندهٔ بازیابی کسر نمی‌شود.

## Dynamic Policy

خانواده‌های `merchant_commission`، `customer_financing_fee`،
`merchant_settlement` در Registry تولید و Policy Maker ثبت شده‌اند.
تنظیمات هر Policy در JSON revision است؛ جدول DB جدا برای هر Policy نیست.

## خارج از محدوده

فاز ۵ بازطراحی Checkout؛ فاز ۶ Payment Link.
بدون دستور صریح وارد فاز پنجم نشوید.
