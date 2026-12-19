# فاز ۵ — گزارش تحویل Checkout (خلاصه فارسی)

**وضعیت:** فاز ۵ **کامل (COMPLETE)** است. فاز ۶ را بدون دستور صریح شروع نکنید.

نسخه انگلیسی: [`phase-5-checkout.md`](phase-5-checkout.md).  
معماری: [`../architecture/checkout-architecture.fa.md`](../architecture/checkout-architecture.fa.md).  
Audit: [`../architecture/checkout-phase5-audit.fa.md`](../architecture/checkout-phase5-audit.fa.md).

## تصمیم‌های قفل‌شده

| # | موضوع | پاسخ |
| --- | --- | --- |
| Q1 | چند FinancingPlan | **ج (C)** — لیست مرتب کدها؛ اولین واجد شرایط |
| Q2 | مرجع گیت Merchant | **بله** — Eligibility فاز ۳؛ Toggle قدیمی حذف |
| Q3 | احراز هویت online/POS | **ب (B)** — شماره + OTP؛ Login معمولی فقط `payment_link` (فاز ۶) |
| Q4 | Channel و POS | **الف (A)** — `channel` روی Terminal؛ POS در Checkout Session |

## پیاده‌سازی‌شده

- Partner Session برای online و POS با Channel مشتق از Terminal.
- Preference پذیرنده جدا از Selection مشتری؛ Offer فقط پس از `PUT .../selection`.
- Resolve FinancingPlan از Policy مرتب + فریز نسخه/کد روی Allocation/Contract.
- Confirm دوباره Eligibility/Agreement را چک می‌کند.
- حذف `POST .../start`، `checkout-decisions`، Toggle قدیمی CreditKind، `OfferPreparationMode`.
- OTP برای online/POS حفظ شد.

## تست

| Suite | نتیجه |
| --- | --- |
| Unit | **3200** پاس |
| Integration | **3396** پاس |
| `make test-all` | **PASS** |
| Race (`checkoutsessionuc` + `merchantsettlementuc`) | **PASS** |

## صریحاً خارج از محدوده

- **صدور `payment_link` شروع نشده (فاز ۶).**

## یادداشت Commit

پیاده‌سازی اصلی روی **`9ce79f5e`** («Phase 5»). گزارش تحویل، همگام‌سازی
مستندات frontend/partner و چند اصلاح fixture/settler ممکن است هنوز
uncommitted باشند — قبل از tag، `git status` را ببینید.
اسرار (مثل `.env.hamravesh`) را commit نکنید.
