# Auricle 2.0

Go остаётся владельцем BlueZ, AAP, PipeWire, MPRIS, StatusNotifierItem, настроек, уведомлений и диагностик. GTK 0.1 продолжает использовать [IPC v1](../IPC.md). Rust-клиент в desktop использует тот же поток JSON Lines, отдельно разбирает события и ответы. Потеря транспорта снимает признак актуальности. Команды с побочными эффектами не повторяются после разрыва. Новые поля опциональны для старых клиентов.

GPUI 0.2.2 из crates.io, лицензия Apache-2.0. Используются системные шрифты. MIT применяется к коду Auricle, условия зависимостей и профилей SOFA остаются самостоятельными. Источники для проверки интеграции — [Zed GPUI](https://github.com/zed-industries/zed/tree/main/crates/gpui), [GPUI Component](https://github.com/longbridge/gpui-component), [опубликованный пакет](https://docs.rs/gpui/0.2.2/gpui/). Для компактных элементов GPUI достаточно непосредственного Render и canvas. Проверять API по закреплённой версии, ветка main отличается.
