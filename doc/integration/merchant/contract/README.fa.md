# تحویل قرارداد Merchant ↔ BNPL، نسخهٔ ۱

> **سند تاریخی:** تعریف‌های قدیمی Participation، اظهارنامه، callback و READY در این بسته دیگر قرارداد اجرایی BNPL نیستند. فایل‌ها برای سابقه نگه‌داری شده‌اند؛ از آن‌ها برای ساخت Consumer، تغییر Proto یا Cutover استفاده نکنید. [راهنمای جاری](../README.md).

> **تصمیم مرحلهٔ دوم:** پیشنهاد تاریخی `merchant_presence.proto` کنار گذاشته شده است. آن را تولید یا مستقر نکنید. Presence فقط ویژگی همان Outlet است. قرارداد مرجع رسمی Merchant هنوز تأیید نشده است.

سلام مسعود، این بسته مبنای پیاده‌سازی نسخهٔ اول همکاری است. برای هر پذیرنده یک حساب BNPL داریم. محیط محصول، RPC آزمایشی و لایهٔ سازگاری با قرارداد قبلی حذف شده‌اند؛ Dev و Production همچنان استقرار، داده و اعتبارنامهٔ جدا دارند.

## فایل‌ها و ترتیب اجرا
1. **Consumer و Callback**: `proto/parstis/merchant/participation/v1/merchant_participation.proto`، قرارداد `kafka/README.fa.md` و جدول گذارهای `integration.fa.md` و `state-machine.json`. Consumer می‌تواند بدون آماده بودن Gateway و Financial توسعه یابد.
2. **اصلاح خوداظهاری**: `openapi.yaml`. همین مسیر و بدنه را مبنا قرار دهید.
3. **Reference و فروش**: Proto مرجع و قرارداد Lifecycle در همین بسته. قبل از بازکردن Terminal و Checkout، اتصال و معنای وضعیت مؤثر را مشترکاً تست می‌کنیم.
4. **پنل**: `gateway.fa.md` + نمونهٔ JSON هدرها. Proto Workspace برای مراجعه در پوشهٔ `proto` است. Adapter لازم برای Resolve روی مسیرهای عملیاتی پنل هنوز تأیید اجرایی نشده؛ تا آن زمان عملیات محافظت‌شده بسته می‌ماند.

این بسته **قرارداد تحویل توسعه** است، نه گزارش استقرار یا پیاده‌سازی. این نسخه جایگزین بستهٔ قبلی است. هیچ داده، پیام یا مدل قدیمی برای این تحویل لازم نیست؛ backfill یا لایهٔ سازگاری تعریف نشده است. Proto جدید، Kafka بدون environment، قواعد گذار، Reference، انتشار Lifecycle و اتصال پنل باید پیاده و مشترکاً پذیرفته شوند. مسیر امن اجرا در `integration.fa.md` آمده است. هیچ TLS key، آدرس محرمانه یا credential در بسته نیست.

نسخهٔ ۱ موجود در سرویس و Go باید **همزمان جایگزین** شود. دو قرارداد موازی نداریم. در Proto شماره‌های باقی‌مانده ثابت‌اند؛ شمارهٔ فیلد حذف‌شده به فیلد دیگری داده نشده است. مسیر پایهٔ Go با گزینهٔ protobuf mapping قابل جایگزینی است:
```sh
protoc -I proto --go_out=paths=source_relative:gen --go-grpc_out=paths=source_relative:gen \
  parstis/merchant/participation/v1/merchant_participation.proto \
  parstis/merchant/reference/v1/merchant_reference.proto
```
پوشهٔ `gen` را ابتدا بسازید و نسخهٔ پلاگین‌ها را در ابزار توسعهٔ Go ثابت کنید. Workspace برای BNPL فقط مرجع قرارداد Gateway است، نه RPC قابل فراخوانی از BNPL.

برای بررسی محلی بسته: `python3 verify_contract.py` با `protoc` و PyYAML. این فرمان کامپایل Proto و fixtureهای gRPC، Kafka و OpenAPI را بررسی می‌کند؛ جای تست سرویس‌ها یا تولید و build کلاینت Go را نمی‌گیرد.
