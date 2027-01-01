# چک‌لیست سرویس‌های بیرونی (فازهای ۱ تا ۶)

متن انگلیسی (مرجع کامل نمونه req/res): [`external-services-checklist.md`](external-services-checklist.md).

## ماتریس خلاصه

| تیم / سرویس | قابلیت | قرارداد | وضعیت BNPL | فعال‌سازی Prod | Fail-closed |
| --- | --- | --- | --- | --- | --- |
| Identity (JWT) | Subject و claimها | `x-auth-*` | مسیرهای BNPL؛ تأیید محیط مشترک باز | Issuer + Gateway | بله |
| Identity Organization | مرجع سازمان شریک | `organization.proto` (پیشنهادی) | **noop** | بعد از ship شدن RPC → grpc | بله |
| Merchant Reference | Outlet/Presence/پذیرش | Proto + Kafka | Projection + فاز ۳–۶ | `provider=grpc`؛ **noop در prod رد می‌شود** | بله |
| CRS | Resolve مشتری با موبایل | gRPC | Wired؛ noop در prod ممنوع | grpc | بله |
| FC پرداخت | حقیقت مالی | قراردادهای پرداخت | فاز ۴–۶ | grpc؛ noop ممنوع | بله |
| FC تسویه فروشنده | payout کمیسیون | RPC پیشنهادی | adapter + noop | بعد از ship FC | بله (بدون payout جعلی) |
| Credit assessment | ورودی ریسک | gRPC | Wired؛ noop در prod ممنوع | واقعی | بله |
| Notification | OTP / یادآوری | gRPC | Wired؛ noop در prod ممنوع | واقعی | بله |
| Gateway | مرز auth و permission | Envoy | الزامی | grants | بله |
| Frontend | UX لینک و Hosted | Swagger | مسیرهای داخلی؛ پذیرش browser/FC باز | انتشار FE پس از آزمون مشترک | تبعیت از سرور |

## تفکیک شکاف‌ها

| شکاف | کلاس |
| --- | --- |
| رد Merchant noop در production | **رفع‌شده BNPL** (۲۰۲۶-۱۲-۰۷) |
| rate-limit resolve، Redis مشترک، proof و ingress خصوصی | زیرساخت + Gateway؛ پذیرش محیط واقعی باز |
| RPC سازمان Identity | تیم بیرونی |
| RPC تسویه Merchant در FC | تیم بیرونی |
| grants permission در Gateway | ops |
| اثبات load HTTP برای resolve/import | BNPL + محیط زنده |

جزئیات نمونه درخواست/پاسخ، permission و معنای خطا در نسخه انگلیسی است.


**فاز ۶:** تنها GET عمومی `/api/v1/payment-links/{payment_link_token}` معاف از JWT است. ادامهٔ خرید متعلق به مشتری از `/api/v1/payment-links/checkout-sessions/{checkout_session_token}` با ورود عادی است؛ پس از بازگشت به `/checkout/{checkout_session_token}` به توکن عمومی قبلی نیاز ندارد. Offer واقعی و نسل پذیرفته‌شده از سرور است؛ بازگشت مرورگر، ACK و `payment_pending` موفقیت نیستند. خرید قبلاً مجاز پس از ابطال منبع قابل پیگیری است، تعهد تازه نیست. پیش از عرضه، قرارداد Presence، وضعیت و نسخهٔ دقیق، نگاشت JWT/CRS، دو حالت مالی واقعی، Redis/proxy، دسترسی و پایش عملیاتی باید جداگانه در محیط مشترک تأیید شوند. [موارد تیمی](../coordination/README.md).
