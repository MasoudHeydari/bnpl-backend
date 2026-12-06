# فاز ۴ — کمیسیون پذیرنده، کارمزد مشتری و تسویه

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

**Gate تولید:** تا تأیید semantics توسط تیم FC، ارسال کمیسیون غیرصفر روی
adapter زنده فعال نیست. fallback خاموش به کمیسیون صفر برای دور زدن محدودیت
ممنوع است؛ با Assessment روشن و Gate بسته، فعال‌سازی با کمیسیون غیرصفر
Fail Closed می‌شود.

## مبنای تاریخ تسویه

مبنای محاسبه: تاریخ مؤثر فعال‌سازی Contract پس از تأیید authoritative از FC.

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

- `merchant_commissions`
- `merchant_settlement_plans`
- `merchant_settlement_installments`

کارمزد مشتری روی `installment_charges` با نوع `bnpl_fee` می‌ماند.
جدول اختصاصی تنظیمات هر Policy ساخته نشده است.

## Lifecycle

1. در Decision، کارمزد مشتری روی پیش‌نویس اقساط مهر می‌شود (قسط اول پیش‌فرض
   صفر؛ غیرصفر end-to-end پشتیبانی می‌شود).
2. با فعال‌سازی معتبر FC: ارزیابی کمیسیون، ساخت Plan/Installment، ثبت
   Entitlement با Gate.
3. Task با `SKIP LOCKED` سررسیدها را Claim می‌کند، بیرون از TX به FC می‌زند،
   نتیجه را Reconcile می‌کند. موفقیت RPC ≠ تسویه مالی قطعی.
   Timeout ≠ Failure قطعی. `ErrNotSupported` باعث settled ساختگی نمی‌شود.
4. هر Installment `idempotency_key` پایدار دارد؛ Retry همان کلید را بازاستفاده
   می‌کند. Network Call داخل Transaction ممنوع است.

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

| سطح | مسیر | Permission |
| --- | --- | --- |
| Admin | `GET .../admin/contracts/{id}/merchant-commission` | `bnpl:merchantcommissions:read:any` |
| Admin | `GET .../admin/contracts/{id}/merchant-settlement-plan` | `bnpl:merchantsettlements:read:any` |
| Merchant | `GET .../merchant/contracts/{id}/commission` | `bnpl:merchantcommissions:read:merchant` |
| Merchant | `GET .../merchant/contracts/{id}/settlement-plan` | `bnpl:merchantsettlements:read:merchant` |

## Dynamic Policy

خانواده‌های `merchant_commission`، `customer_financing_fee`،
`merchant_settlement` در Registry تولید و Policy Maker ثبت شده‌اند.
تنظیمات هر Policy در JSON revision است؛ جدول DB جدا برای هر Policy نیست.

## خارج از محدوده

فاز ۵ بازطراحی Checkout؛ فاز ۶ Payment Link.
بدون دستور صریح وارد فاز پنجم نشوید.
