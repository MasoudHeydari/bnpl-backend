# هماهنگی BNPL با Notification

BNPL مالک زمان انقضا، قالب تجاری و گردش مصرف OTP است؛ Notification مسئول پذیرش ماندگار درخواست ارسال و ارتباط با ارائه‌دهندهٔ کانال است. رسید پذیرش SMS مدرک دریافت یا تأیید موفق OTP نیست.

<a id="notification-001"></a>

## NOTIFICATION-001: ارسال OTP و یادآوری
**فاز:** Checkout و Repayment · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای Hosted OTP و ارسال اعلان بله.

[Proto موجود](../../../proto/notification/submission/v1/notification.proto) `SubmitNotification` با `template_id`، `recipient`، `variables`، `idempotency_key`، `correlation_id` و `expires_at`. مثال بی‌دادهٔ واقعی: `template_id=bnpl.external_checkout_otp.v1`، مهلت معتبر، گیرندهٔ canonical. تیم ارسال template grant مبتنی بر mTLS، TTL و quota را در محیط مقصد فعال و آزمون کند. `ACCEPTED` یعنی پذیرش در سامانهٔ ارسال؛ `ALREADY_EXISTS` با محتوای متفاوت، `PERMISSION_DENIED` و `RESOURCE_EXHAUSTED` نباید پذیرش تلقی شوند؛ `UNAVAILABLE` با همان کلید و در TTL قابل retry است. کد، گیرنده و variables حساس در Log نیایند. پذیرش: OTP واقعی کنترل‌شده، replay بدون ارسال دوباره، expiry، رد template غیرمجاز، و reminder در برابر قطع کوتاه سرویس. مرجع [چک‌لیست](../../integration/external-services-checklist.md) و [Checkout](../../architecture/checkout-architecture.md).

**مرز فاز ۶:** ورود عادی Payment Link هیچ OTP خرید یا قالب Notification تازه‌ای اضافه نمی‌کند. قرارداد OTP Online/POS و یادآوری اقساط تغییر نمی‌کند؛ این وابستگی فقط برای جریان‌های موجود پابرجاست.
