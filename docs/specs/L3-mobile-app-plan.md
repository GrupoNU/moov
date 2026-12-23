# Plan L3 — Muu para el celular: app nativa Gmail-class para Android e iOS

> **Estado:** v1.1 — **aprobado por los mantenedores el 2026-12-23** (§9). En ejecución: M0, M1 y M2.
> **Fecha:** 2026-12-19
> **Mandato de los mantenedores:** Muu es el webmail moderno, Gmail-class, para quien tiene su correo en Mailcow. La app móvil hace lo mismo en el teléfono: **la web para la computadora, la app para el celular**. Una app **nativa** para Android y iOS, con la misma vara Gmail-class, donde el usuario **agrega la cuenta y listo**, y puede agregar **más de una**.
> **Evidencia:** el canon móvil `docs/research/08-gmail-mobile-canon.md` (app de Gmail en Android e iOS, verificado contra documentación de Google recuperada el 2026-12-19) y una investigación técnica de arquitectura, protocolos, seguridad y tiendas, cuyas conclusiones se registran en §3. Lo que no se pudo verificar no funda decisiones y queda listado en §8.

---

## 1. Qué es Gmail-class en el teléfono (lo que el canon cambió)

- **El rival ya está instalado.** La app de Gmail acepta cuentas IMAP de terceros: alguien con Mailcow puede usarla hoy. Pero para Google esas cuentas son de segunda: la conexión es "a standard IMAP connection" por sondeo, con hasta 15 minutos de demora, y Gmailify (que daba "Better email notifications on mobile") deja de existir en enero de 2027 (canon 08). **La vara de Muu no es "Gmail con una cuenta IMAP": es Gmail con una cuenta de Google.** Correo al instante, búsqueda completa del servidor, conversaciones, posponer, silenciar, programar, filtros y la marca del dominio.
- **El alta es el producto.** En Gmail, una cuenta que no es de Google pide servidor, puerto, tipo de seguridad y, si hay 2FA, un app password. En Muu el usuario escribe su dirección y su contraseña, y nada más (§3, A-M2).
- **Push real exige un emisor del servidor.** En iOS ninguna app de terceros puede mantener una conexión abierta en segundo plano: solo un push de APNs despierta la app, y solo lo puede mandar el equipo que publica la app. Muu ya detecta el correo nuevo en ~500 ms (watcher NOTIFY); falta llevar ese aviso al teléfono (§4, M2-M3).

## 2. Principios

- **P1. Gmail define qué existe; Muu lo lleva a Mailcow.** Toda pantalla y todo gesto cita el canon 08. Lo que Gmail no tiene se decide con el filtro del canon 06 §1.
- **P2. Un solo cerebro: el servidor Muu.** La app es un cliente JMAP estándar (RFC 8620/8621); todo lo que ya hace el servidor (búsqueda, hilos, snooze, envío con deshacer, filtros) no se reimplementa en el teléfono. Lo propio de Muu se activa por *capability* anunciada en la sesión, así la app funciona, con menos funciones, contra cualquier servidor JMAP.
- **P3. La contraseña nunca la toca la app.** Se escribe en la página de ingreso del propio Muu del usuario; el teléfono guarda solo una sesión de dispositivo revocable, atada al chip del teléfono.
- **P4. Nadie en el medio ve el correo.** Ni el relay de notificaciones del publicador, ni Apple, ni Google: el aviso viaja cifrado de punta a punta entre el Muu del operador y el teléfono.
- **P5. Las mismas tres capas de seguridad HTML que la web.** Saneado en el servidor, saneado en el cliente con la misma política, y render sin JavaScript bajo CSP.
- **P6. Nativo de verdad.** Listas, gestos, notificaciones, llavero, compartir y "app de correo por defecto" del sistema. Ninguna pantalla es una web envuelta.
- **P7. Medido en dispositivos reales.** Arranque, scroll de 100.000 filas, latencia del aviso y memoria de la extensión de notificaciones se miden en teléfonos, no en simulador.

## 3. Arbitrajes registrados (2026-12-19)

- **A-M1.** La vara es la cuenta de Google en la app de Gmail, no "Otra cuenta (IMAP)".
- **A-M2. Alta = dirección + contraseña, sin que la app vea la contraseña.** El usuario escribe su dirección; la app encuentra el Muu de ese dominio (§4, M1) y abre, en la hoja del navegador del sistema (ASWebAuthenticationSession en iOS, Custom Tabs en Android), **la página de ingreso de ese Muu con la marca del dominio**. Ahí escribe la contraseña y vuelve a la app ya adentro (OAuth 2.0 para apps nativas con PKCE, perfil `draft-ietf-mailmaint-oauth-public`). Atajo: desde la web ya abierta, "Agregar a tu teléfono" muestra un QR de un solo uso. Nunca se piden servidor, puerto, tipo de seguridad ni app passwords; solo TLS, sin opción de "continuar sin cifrar".
  *Por qué no un formulario de contraseña dentro de la app:* el perfil de clientes nativos lo prohíbe, facilita el phishing y no sirve el día que el dominio tenga 2FA o un proveedor de identidad. Para el usuario son los mismos dos datos.
- **A-M3.** Gestos de deslizar: el conjunto de Android (incluye Silenciar) en ambas plataformas; por defecto Archivar a los dos lados; todo verbo de gesto existe también como acción accesible y en el menú ⋮.
- **A-M4.** Sin barra inferior: en Gmail existe solo para Chat, Meet e IA, todo fuera de alcance.
- **A-M5.** Notificaciones: Todas / Ninguna por cuenta, y por carpeta. Por defecto, solo Recibidos. "Solo alta prioridad" queda para la fase de IA.
- **A-M6.** Los ajustes administrativos (filtros, reenvío, enviar como) pueden quedarse en la web en la primera versión, como hace Gmail.

- **A-M11. Diseño aprobado por los mantenedores (2026-12-23).** La carpeta principal se llama **"Recibidos"** en la app y en la web, como en Gmail. El logo de la empresa ocupa el lugar de la foto personal, arriba a la derecha: identifica la cuenta activa. La cara con los ojos cerrados aparece solo en la bandeja vacía. Con el teléfono bloqueado, el aviso muestra remitente y asunto, nunca el texto del correo.

### Decisiones de base que no pueden esperar (2026-12-23)

Una app instalada no se corrige desde el servidor, así que esto queda fijado antes de la primera línea de código. Obliga a M1, M2, M5, M6 y M11.

- **A-M7. Ingreso ≠ cuenta.** Un ingreso (una sesión de dispositivo) puede dar acceso a **varias** cuentas JMAP; el ejemplo es el buzón de soporte de RFC 8620 §1.6.2. La base local, los avisos y el selector se identifican por servidor + ingreso + `accountId`, nunca por "la cuenta del ingreso". En la primera versión puede haber una sola; el modelo no lo supone.
- **A-M8. Estados como códigos, con salida para lo desconocido.** Todo estado que la app muestre (en especial el resultado de entrega **por destinatario**) viaja como código estable, nunca como texto, e incluye `unknown`. Un código que la app no conoce se muestra como desconocido; nunca como éxito ni como error.
- **A-M9. El tipo de aviso va dentro del mensaje cifrado.** El relay no lo conoce. La app tolera un tipo que no entiende: muestra un aviso genérico y sincroniza.
- **A-M10. Las sesiones nacen con alcances.** Cada token lleva alcances explícitos y el servidor **niega por defecto** lo que no reconoce. La app oficial pide los suyos; un cliente futuro puede recibir menos.

## 4. El programa — épicas

Tallas: S (días), M (1-2 semanas), L (2-4 semanas), XL (más). **Revisión reforzada** = especificación L2 propia, auditoría independiente y tests de mutación, como en las épicas de seguridad anteriores.

### Servidor (muud y el relay)

**M1 — Sesiones de dispositivo y descubrimiento [L] — revisión reforzada, L2 propia.**
- Muu como servidor de autorización para clientes nativos: metadata (RFC 8414 / RFC 9728) en cada host, Authorization Code + PKCE S256, `iss` (RFC 9207), refresh token rotado con detección de reuso (revoca la familia), access token corto, **DPoP (RFC 9449)** con la clave en el Secure Enclave / StrongBox.
- Tabla de sesiones como **generalización** de las sesiones delegadas (`kind = delegated | device | browser`), para que la fase C del ciclo de credenciales de la web sea la misma pieza. Suspender o borrar una cuenta mata sus sesiones de dispositivo (test de mutación).
- Emparejamiento por QR desde la web (código de un solo uso, ~120 s, ligado a la sesión web).
- Página "Tus dispositivos" en la web y en la app: último uso, cerrar uno o todos, **borrado remoto** (el siguiente contacto responde `revoked` y la app borra todo lo de esa cuenta). Aviso de nuevo dispositivo al buzón.
- Descubrimiento: endpoint público de confirmación por dominio, apoyado en el host binding (un dominio, una puerta), sin enumerar casillas. La app prueba, en paralelo: PACC (`draft-ietf-mailmaint-pacc`), SRV `_jmap._tcp` (RFC 8620 §2.2), `.well-known/jmap` del dominio y, como último recurso y con confirmación explícita, `mail.`/`webmail.` del dominio. `muuctl discovery print-dns <dominio>` imprime los registros que el operador debe publicar.

**M2 — Push en el servidor [L] — revisión reforzada, L2 propia.**
- `PushSubscription` (RFC 8620 §7.2) con verificación, `expires` y tope por cuenta; VAPID (RFC 9749); `EmailPush`/`EmailCount` (`draft-ietf-jmap-emailpush`) tras una capability propia hasta que sea RFC; cifrado RFC 8291 (stdlib de Go, sin dependencias nuevas).
- Anti-SSRF (el validador del proxy de imágenes) y **allow-list de servicios de push configurable por el operador** (relay del publicador, servicios Web Push conocidos, distribuidores UnifiedPush habilitados). Coalescing, backoff, borrado ante 404/410. Revocar un dispositivo destruye sus suscripciones.
- Política de contenido por operador: resumen cifrado (por defecto) o sin contenido. Nunca texto en claro.

**M3 — Relay de notificaciones [M] — revisión reforzada.**
- Binario Go en este repo (AGPL), operado por el publicador en su infraestructura: recibe Web Push, **verifica la firma VAPID** del Muu emisor y reenvía el blob cifrado a APNs (alerta + `mutable-content`) o FCM (alta prioridad).
- Guarda solo `id opaco → token del dispositivo, plataforma, clave VAPID autorizada`. Ningún correo, host ni dirección. Métricas, límites por endpoint y por clave, purga ante tokens inválidos.
- Quien compile su propia app corre su propio relay con sus claves. El relay del publicador acepta solo la app del publicador.

### Código compartido

**M0 — `@muu/core` [M].** Extraer de `web/` un paquete TypeScript sin dependencias del navegador: cliente JMAP, gramática de búsqueda, i18n, lógica de `mail/*`, espejo de la política HTML. La web y la app lo consumen; sus tests se mudan con él. Versionado propio.

### App

**M4 — Base de la app [M].** Proyecto Expo (SDK 58, New Architecture, dev client propio y CNG; nunca Expo Go) en `mobile/`. Navegación según el canon: barra de búsqueda arriba con el avatar de la cuenta a la derecha, menú lateral con carpetas y etiquetas, botón Redactar flotante abajo a la derecha. Tema claro/oscuro, tipografía dinámica, TalkBack/VoiceOver desde el día uno. La marca de cada cuenta (logo y color) viene de su Muu.

**M5 — Cuentas [M-L].** Alta según A-M2 (descubrimiento → hoja del sistema → dentro), QR, varias cuentas con el selector en el avatar, **"Todas las bandejas"**, "Quitar de este dispositivo" con borrado verificable. Errores con nombre y paso siguiente: contraseña incorrecta, casilla suspendida o de solo lectura, servidor sin Muu ("pedile a tu administrador que lo instale"), certificado inválido.

**M6 — Almacenamiento y sincronización [L].** Un SQLite cifrado (SQLCipher) por cuenta, clave en el hardware; sincronización delta con JMAP `/changes`; "días de correo para sincronizar" (por defecto: encabezados de Recibidos completos y 90 días del resto, cuerpos de 30 días, adjuntos a pedido con tope de 500 MB); bandeja de salida idempotente por Message-ID que delega deshacer y programar al servidor; búsqueda local FTS5 sobre lo sincronizado. Empieza con un **spike medido** expo-sqlite vs op-sqlite sobre 100.000 filas.

**M7 — Lista y triage [L].** FlashList v2; anatomía de fila del canon; tirar para actualizar; selección tocando el avatar o con pulsación larga; dos gestos configurables (A-M3); Archivar/Borrar según "al quitar mensajes"; leído/no leído, destacar, mover, etiquetas, posponer, silenciar, spam; deshacer en barra inferior para todo.

**M8 — Lector [L] — revisión reforzada.** Vista de conversación (mensajes anteriores plegados, citas recortadas), responder/responder a todos/reenviar al pie. HTML con las tres capas: el servidor sin cambios, saneado en el cliente con `parse5` y la **misma** política, y WebView **sin JavaScript** con la CSP de la web, navegación interceptada, enlaces siempre afuera, sin vista previa de enlaces. Imágenes por el proxy con "preguntar antes" e indicador de remitente no autenticado. Adjuntos con la vista previa del sistema.

**M9 — Redactar [L].** Redactar, responder y reenviar; selector "De" con las identidades; destinatarios con sugerencias; Cc/Cco; adjuntos desde cámara, fotos y archivos; firma del móvil con respaldo en la de la cuenta; programar envío; deshacer envío; borradores automáticos.

**M10 — Búsqueda [M].** Caja arriba, sugerencias, filtros rápidos (De, Para, Etiqueta, Adjunto, Fecha, No leídos) que generan operadores, operadores escritos a mano (la gramática de `@muu/core`), resultados del servidor y, sin conexión, de lo sincronizado, avisándolo.

**M11 — Notificaciones nativas [L] — revisión reforzada.** iOS: Notification Service Extension en Swift que descifra el aviso y arma "Remitente — Asunto" (y, si hace falta, lo pide directo al Muu dentro de los 30 s). Android: servicio de FCM en Kotlin que descifra y siempre muestra una notificación visible. Un grupo de canales por cuenta; agrupación por conversación; badge; acciones Archivar o Borrar (configurable), Responder en línea, Marcar como leído (con desbloqueo para las que escriben); respeto del "ocultar contenido sensible" de la pantalla de bloqueo. UnifiedPush como opción en Android.

**M12 — Integración con el sistema [M].** App de correo por defecto (entitlement de Apple; filtros `SENDTO`/`SEND` en Android), `mailto:`, "Compartir → Muu", ajustes por cuenta y por dispositivo según el canon, atajos de teclado externo (la misma tabla que la web), dos paneles en tabletas y plegables.

**M13 — Publicación [M].** Fichas de tienda, etiquetas de privacidad (Apple) y seguridad de datos (Google), declaración de cifrado, un **Muu de demostración** con casilla dedicada para la revisión de Apple, pipeline de builds firmados con el tag de fuente exacto de cada versión enlazado desde "Acerca de", beta cerrada (TestFlight y prueba interna de Play) antes del lanzamiento.

**M14 — Gate final [M].** Matriz de dispositivos reales (iOS y Android, gama media y alta, versiones mínimas), e2e en dispositivo, metas de rendimiento (P7), auditoría de seguridad independiente sobre M1/M2/M3/M8/M11, accesibilidad.

### Orden y dependencias

```
M0 ─┬─▶ M4 ─▶ M5 ─▶ M6 ─▶ M7 ─▶ M8 ─▶ M9 ─▶ M10 ─▶ M12 ─▶ M13 ─▶ M14
M1 ─┘           ▲
M2 ─▶ M3 ─────────────────────────────────────▶ M11 ──────────┘
```
M1, M2 y M0 arrancan en paralelo; la app empieza apenas existe M0 y se conecta a M1 en M5.

## 5. Primera versión en las tiendas (alcance)

**Entra:** M0-M14 completos.
**Queda para después, con nombre (decisión, no deriva):** widgets de inicio y bloqueo; bloqueo biométrico propio (por canon se usa el del sistema); filtros, reenvío y respuesta automática editables desde la app (A-M6; se editan en la web); App Attest / Play Integrity (solo como señal, nunca requisito, para no romper los builds comunitarios); federación con el OAuth2 de Mailcow como proveedor de identidad (fase B del ciclo de credenciales); funciones de IA.

## 6. Decisiones para aprobar

| # | Decisión | Recomendación |
|---|---|---|
| **D-M1** | Arquitectura | App → servidor Muu por JMAP estándar; extras de Muu por capability. *(Aprobado en conversación el 2026-12-19.)* |
| **D-M2** | Tecnología | React Native + Expo (SDK 58), con piezas nativas en Swift/Kotlin donde el sistema lo exige (notificaciones, compartir). *(Aprobado en conversación el 2026-12-19.)* |
| **D-M3** | Código compartido | Paquete `@muu/core` consumido por la web y la app (M0). |
| **D-M4** | Alta de cuenta | A-M2: dirección en la app, contraseña en la página de ingreso del Muu del dominio (hoja del sistema, OAuth + PKCE); QR como atajo. |
| **D-M5** | Sesión del teléfono | Sesión de dispositivo con refresh rotado y DPoP en el chip; página "Tus dispositivos" y borrado remoto. Adelanta la fase C de credenciales de la web. |
| **D-M6** | Notificaciones | `PushSubscription` + VAPID + aviso cifrado; relay propio del publicador; **no** usar servicios de push de terceros (como el de Expo); UnifiedPush opcional en Android. Por defecto, resumen cifrado; el operador puede elegir sin contenido. |
| **D-M7** | Salida de Muu hacia servicios de push | Solo hacia una allow-list configurable por el operador, con anti-SSRF. |
| **D-M8** | HTML en la app | Las tres capas de la web (M8). |
| **D-M9** | Datos en el teléfono | SQLite cifrado por cuenta, defaults de §4 M6, borrado verificable al quitar o revocar. |
| **D-M10** | Licencia para las tiendas | **AGPL-3.0 + permiso adicional (§7 de la AGPL) que autoriza distribuir por las tiendas** con el código fuente de cada versión publicado. **Agregarlo antes del tag v1.0 y de la primera contribución externa** (con DCO, después haría falta el consentimiento de cada contribuidor). Redacción revisada por un abogado. |
| **D-M11** | Publicación | Con las cuentas de desarrollador del publicador; relay en su infraestructura; Muu de demostración para la revisión de Apple. |
| **D-M12** | Alcance de la primera versión | §5. |
| **D-M13** | Nombre de la app en las tiendas | **Muu** (decidido el 2026-12-23). |

## 7. Riesgos

1. **El relay es un servicio crítico nuevo:** si cae, no hay avisos para nadie. Necesita metas de disponibilidad, monitoreo, rotación de las claves de APNs/FCM y plan de continuidad; UnifiedPush mitiga en Android.
2. **La ventana de licencia (D-M10)** se cierra con la primera contribución externa al código que comparta la app.
3. **La autenticación nueva (M1)** es la superficie de seguridad más grande desde las sesiones delegadas.
4. **Límites del sistema para notificaciones:** la extensión de iOS tiene ~24 MB y ~30 s; Android baja la prioridad de los avisos que no muestran nada. Si fallan, el aviso queda genérico ("Correo nuevo"); se mide en dispositivos (P7).
5. **El descubrimiento automático en la práctica:** pocos operadores publicarán SRV o PACC al principio; el QR y la confirmación de host cubren el resto. Se mide la tasa de éxito en la beta.
6. **Mantenimiento de las piezas nativas:** cada versión mayor de Expo y de iOS puede romper la extensión de notificaciones; hay que presupuestarlo por versión.
7. **Revisión de las tiendas:** plazos del entitlement de app de correo por defecto, interpretación de las etiquetas de privacidad cuando el correo va al servidor del operador.

## 8. No verificado (no funda decisiones)

Que el OAuth2 de Mailcow soporte PKCE o refresh tokens (se resuelve en la fase B); los límites exactos de la extensión de notificaciones de iOS (fuentes: foros); la postura actual de la FSF sobre las tiendas; la clasificación de exportación del cifrado de la app; cómo declarar el contenido del correo en las etiquetas de privacidad; el comportamiento de una CSP por `<meta>` en los WebView de cada plataforma (test obligatorio en M8); rendimiento de las bases SQLite (spike de M6); el registro UNSOURCED del canon 08.

## 9. Aprobación

**Aprobado por los mantenedores el 2026-12-23**: D-M3 a D-M13 con las recomendaciones de §6 (D-M1 y D-M2, el 2026-12-19). M0, M1 y M2 arrancan en paralelo; M1 y M2 empiezan por su especificación L2 y no se codifican hasta que esa especificación pase la auditoría.
