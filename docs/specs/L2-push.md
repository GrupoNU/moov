# Spec L2 — Push desde el servidor (M2) y relay de notificaciones (M3)

> **Estado:** v1 — **para auditoría**. No se codifica hasta que pase la auditoría independiente (plan L3 §9).
> **Fecha:** 2026-12-23 · **Nivel:** L2 · **Autor:** mantenedores de Muu
> **Base:** `L3-mobile-app-plan.md` §2 (P2, P4, P7), §3 (A-M5, A-M7…A-M10), §4 (M2, M3, M11), §7, §8 · ADR-001 §2, §4, §5 · `L2-jmap-write.md` (W-A4) · `L2-sync-engine.md` §2.5 · canon `research/08` §12
> **Hito de cierre:** un correo entregado por SMTP a una casilla de prueba aparece como notificación con remitente y asunto en un iPhone y en un Android reales, con la app cerrada, sin que el relay, Apple ni Google puedan leer nada; apagar el relay dos horas no pierde ni duplica avisos.
> **Convención:** todo estándar o hecho de plataforma citado aquí se verificó contra la fuente viva el 2026-12-23 (§24). Lo que no se pudo verificar está en §23 y no funda ninguna decisión. Los nombres de host son de ejemplo (`mail.example.com` = el Muu de un operador, `relay.example.com` = el relay del publicador).

---

## 1. Objetivo y no-alcance

**Objetivo.** Llevar al teléfono, con la app cerrada, lo que el watcher ya sabe en ~500 ms: que llegó correo. Dos piezas:

- **M2, en `muud`:** `PushSubscription` (RFC 8620 §7.2), VAPID (RFC 8292, anunciado según RFC 9749), cifrado de punta a punta (RFC 8291), el objeto de aviso de correo (`draft-ietf-jmap-emailpush-06`, tras una capability propia), una cola durable y las reglas de qué avisa y qué no.
- **M3, binario `muu-relay`:** recibe Web Push estándar del Muu de cualquier operador y lo reenvía a APNs o FCM, sin poder leerlo y sin base de datos de dispositivos.

**No-alcance.** La extensión de notificaciones de iOS, el servicio de Android, canales, acciones y agrupación (M11). Las sesiones de dispositivo (M1; solo el contrato de §12). La interfaz de Web Push de la PWA (decisión vigente: la web avisa solo en primer plano; §11 solo garantiza que el diseño lo permite). "Solo alta prioridad" (fase de IA, A-M5).

## 2. Lo que el código hace hoy

Cuando un documento y el código discrepan, vale el código; las discrepancias están en §22.

| Hecho | Dónde |
|---|---|
| El push actual es **solo SSE** (RFC 8620 §7.3): `GET /jmap/eventsource`, un evento `state` al conectar y uno por cambio, `ping` a pedido. No existe `PushSubscription`, ni VAPID, ni ningún envío saliente de avisos. | `internal/jmaphttp/eventsource.go:156`, `:243`, `routes.go:35`, `session.go:173` |
| El broker es **en memoria, por proceso**, y publica solo "la cuenta N cambió": ni qué cambió, ni estados, ni persistencia. Un casillero por suscriptor, se pisa el más viejo. Un reinicio lo vacía. | `internal/sync/broker.go:74-80`, `:198`, `:262` |
| El tope de conexiones SSE por cuenta **cuenta los suscriptores del broker** (`Subscribers`). Cualquier consumidor nuevo del broker le resta cupo al navegador. | `internal/jmaphttp/eventsource.go:201`, `cmd/muud/jmap.go:446` |
| El watcher mantiene **una conexión NOTIFY por cuenta, siempre**, con debounce de 150 ms (tope 2 s), latido de 2 min y reconciliación cada 15 min. | `internal/sync/watcher.go:54`, `:60`, `:105`, `:135` |
| Un evento NOTIFY solo dice "esta carpeta cambió"; la respuesta es siempre una pasada incremental. El aviso al broker sale **después** de avanzar el cursor y solo si hubo cambios. | `internal/sync/watcher.go:25-34`, `internal/sync/incremental.go:163-183` |
| Los mensajes nuevos entran por **un único embudo**, `fetchAndStore`, que recibe la fase: `PhaseIncremental` (pasada incremental), `PhaseRecent` y `PhaseBackfill` (sincronización inicial y relleno). | `internal/sync/pipeline.go:71`, `incremental.go:435`, `phases.go:71`, `phases.go:273` |
| La reconexión, el overflow y el reconciler usan **la misma pasada incremental** (`sweepAll`): el correo que llegó con `muud` caído entra como `PhaseIncremental`, igual que el correo en vivo. | `internal/sync/watcher.go:490`, `:635`, `:836`, `reconciler.go:333` |
| El commit de un lote es: insertar → referencias de blobs → hilos → **silenciar**. `InsertMessages` informa qué filas creó de verdad (id 0 = ya existía). | `internal/sync/pipeline.go:421-482`, `internal/store/messages.go:52` |
| Silenciar archiva por IMAP MOVE **después** de insertar en Recibidos, no devuelve nada y, si la cuenta no tiene carpeta de archivo o el MOVE falla, la respuesta **se queda en Recibidos**. | `internal/sync/mute.go:223`, `:119` |
| Despertar un pospuesto es un **APPEND con fecha interna nueva** y las banderas conservadas (un mensaje leído vuelve leído); la fila se refleja en el store por el ejecutor, en carrera con la pasada del watcher. | `internal/sync/snooze.go:282`, `:314`, `internal/sync/append.go:172`, `:184` |
| Un envío que falla para siempre queda `failed` y solo avisa al broker. | `internal/submit/outbox.go:596-604` |
| El validador anti-SSRF vive **privado dentro del proxy de imágenes**: veta la dirección realmente marcada, tras la resolución DNS; permite `http`, puertos 80/443 y hasta 5 redirecciones. | `internal/jmaphttp/imgproxy.go:251`, `:285`, `:342`, `:367`; `internal/config/jmap.go:105-111` |
| La preferencia de avisos existente es por cuenta y de dos valores (`new`/`off`), pensada para el aviso en primer plano de la web. No hay nada por dispositivo ni por carpeta. | `internal/store/prefs.go:194-200`, `:90` |
| Autenticación: Basic contra Dovecot o Bearer de sesión delegada. `Identity` no tiene sesión de dispositivo ni alcances. | `internal/jmaphttp/middleware.go:28`, `auth.go:54`, `delegated.go:507` |
| Las extensiones propias se anuncian bajo `https://github.com/GrupoNU/muu/ns/`, y un cliente que no las nombra en `using` no las ve. | `internal/jmap/capabilities.go:6`, `:36-62` |
| Última migración: `0016`. Go `1.27.0`; `golang.org/x/crypto` ya está en el árbol, pero no hace falta (§5.5). | `internal/store/migrations/`, `go.mod` |
| El service worker de la PWA no tiene manejador `push`. | `web/public/sw.js` |

## 3. Decisiones registradas

Cada una con su razón y la opción descartada. Las que necesitan a los mantenedores están en §20.

| # | Decisión | Por qué | Descartado |
|---|---|---|---|
| **P-1** | **El relay no guarda dispositivos.** El endpoint que la app recibe es una cápsula sellada (AES-256-GCM) con el token del dispositivo, la plataforma y la clave VAPID autorizada. El relay la abre en cada pedido. Único estado compartido: una lista de revocación de ids aleatorios. | No hay base que robar, escalar es agregar instancias y no hay purga que pueda fallar. **Es más estricto que el plan L3**, que aceptaba una tabla `id → token, plataforma, clave`. | La tabla del plan: una copia de todos los tokens en un solo lugar, y una purga de la que depende la privacidad. |
| **P-2** | **Todo cuerpo de push mide exactamente 2048 bytes.** | El tamaño deja de filtrar el largo del asunto, y no distingue un aviso de correo de una verificación. Entra con margen en APNs, FCM y Web Push (§6.2). | Relleno por tramos (filtra el tramo); tamaño libre (filtra el largo). |
| **P-3** | **La cola guarda hechos, no textos.** Guarda "mensaje 812 para la suscripción 7"; el asunto se lee del store al enviar. | No hay una segunda copia del contenido en reposo; el estado se evalúa en el último momento (si ya se leyó, no se envía); juntar varios avisos es gratis. | Guardar el aviso ya armado: copia el asunto a otra tabla y lo envía aunque ya esté leído. |
| **P-4** | **Los avisos de correo siguen el modelo de `draft-ietf-jmap-emailpush-06`** (`emailPush`, `emailCount`, `EmailPush`, `EmailCount`), anunciados bajo la capability propia `https://github.com/GrupoNU/muu/ns/push` con el número de borrador. Lo propio va con prefijo `muu:`. | El borrador es de grupo de trabajo, activo (versión -06 del 2026-12-08, vence 2027-06-11) y puede cambiar: una app instalada no se corrige desde el servidor. Cuando sea RFC se anuncia además el URN estándar. | Usar ya `urn:ietf:params:jmap:emailpush`: ocupa un nombre del registro IANA con una semántica que puede moverse. Inventar un formato propio: costo de migración sin beneficio. |
| **P-5** | **Solo una sesión con identidad propia puede suscribirse** (sesión de dispositivo con alcance `push`; mañana, sesión de navegador). Basic y sesiones delegadas reciben `forbidden`. | RFC 8620 §7.2 exige destruir la suscripción cuando la credencial se revoca. Con Basic no hay nada que revocar salvo la contraseña. | Aceptar Basic con vencimiento a 7 días: una suscripción que sobrevive a "cerrar sesión". |
| **P-6** | **`keys` es obligatorio.** Una suscripción sin claves se rechaza. | P4 del plan. RFC 8620 lo deja opcional, pero §8.7 lo exige cuando hay un tercero en el medio, que es siempre nuestro caso. | Permitir avisos en claro "sin contenido": un `StateChange` en claro ya filtra actividad. |
| **P-7** | **Lo único que el relay sabe del aviso es su clase**: visible (`Urgency: high` o `normal`) o silencioso (`low` o `very-low`). El tipo va cifrado (A-M9). | Apple y Google exigen declarar si el aviso se muestra (`apns-push-type`, prioridad de FCM). Esa distinción ya la ve el sistema operativo; no se puede esconder. | Mandar todo como visible y filtrar en el teléfono: requiere un permiso especial de Apple. Mandar el tipo en claro: viola A-M9. |
| **P-8** | **El aviso de correo no lleva `Topic`.** Solo lo lleva la clase silenciosa, con un valor constante por suscripción. | Un `Topic` por conversación permitiría al servicio de push agrupar mensajes del mismo hilo; y FCM admite solo 4 claves de colapso por dispositivo. El agrupamiento por conversación se hace en el teléfono. | `Topic` por hilo. |
| **P-9** | **El descarte en el teléfono viaja como una foto, no como un evento**: la lista de avisos que siguen vigentes y el contador. | Una foto se puede pisar con otra más nueva y sobrevive a pérdidas; un "borrá el 812" perdido deja el aviso para siempre. | Un mensaje de descarte por correo leído. |
| **P-10** | **El contador de la insignia viaja cifrado.** El relay nunca ve un número. | P4. Costo asumido: en iOS la insignia puede atrasarse (§7.4). Es la decisión D-P2 de §20. | `aps.badge` en claro, puesto por el relay. |
| **P-11** | **El relay no encola.** Responde cuando APNs o FCM respondieron. La cola durable es la de `muud`. | Un solo dueño de los reintentos; el relay puede reiniciarse en cualquier momento sin perder nada. | Cola en el relay: estado, pérdida al reiniciar y dos lógicas de reintento. |
| **P-12** | **Registro en el relay con prueba de posesión**, sin cuentas ni atestación: el relay manda un desafío por push silencioso al token y solo entrega el endpoint a quien lo devuelve. | Sin esto, quien conozca un token ajeno podría atarlo a su clave. App Attest y Play Integrity quedan fuera como requisito (plan §5). | Registro abierto; atestación obligatoria (rompe los builds comunitarios). |
| **P-13** | **El VAPID de Muu no incluye `sub` por defecto.** | RFC 8292 lo marca SHOULD y es un contacto: mandaría el correo del operador a cada servicio de push. Se configura solo para servicios que lo exijan. | `sub` obligatorio. |
| **P-14** | **Avisos por correo propio:** se omite el aviso de un mensaje cuyo Message-ID coincide con un envío hecho por Muu desde esa cuenta. | Es un hecho que el servidor conoce con certeza. Lo que Gmail hace con el correo que uno se manda a sí mismo no está documentado (§23). | Omitir todo correo cuyo remitente sea la propia cuenta: silenciaría las notas a uno mismo enviadas desde otro cliente. |
| **P-15** | **Correo atrasado** (más de 10 min entre la entrega y el aviso): un solo aviso resumido por cuenta; pasado un día, ninguno. | Tras una caída de `muud` o del relay nadie quiere cuarenta avisos; tampoco silencio. | Avisar cada uno; no avisar ninguno. |
| **P-16** | **El validador anti-SSRF se extrae a `internal/netguard`** y lo usan el proxy de imágenes y el push, cada uno con su política. | Hoy es privado de `jmaphttp` y permite `http` y redirecciones, que el push no debe permitir. | Copiarlo: dos listas de rangos que divergen. |
| **P-17** | **Un consumidor interno del broker no cuenta como conexión SSE.** | Hoy contaría (§2) y cada cuenta con push perdería una de sus 4 conexiones de navegador. | Suscribirse con `StateEvents` tal cual. |

## 4. Modelo de amenazas

Qué puede saber o hacer cada actor. "Contenido" es remitente, asunto, vista previa, carpeta, cuenta y tipo de aviso.

| Actor | Ve / puede | No ve / no puede |
|---|---|---|
| **Relay** (publicador) | La **IP de origen del servidor del operador**, y con ella, por DNS inverso, casi siempre su nombre de host: un servidor de correo publica su PTR. La clave pública VAPID de esa instalación (un seudónimo estable). Para cada aviso: a qué token va, la plataforma, la hora, la clase (visible o silencioso) y el TTL. Con eso puede estimar cuántos dispositivos tiene cada servidor y a qué horas recibe correo cada uno. Puede descartar, demorar o repetir avisos, y mandar un aviso de relleno ("Correo nuevo") a cualquier dispositivo del que haya visto el endpoint. | El contenido (cifrado con claves que solo tienen el Muu y el teléfono). La dirección, la cuenta, la carpeta. Ni fabricar un aviso con contenido válido. |
| **Apple / Google** | El token, la app, la IP del relay (no la del operador), la hora, el tamaño (constante), la clase. El identificador de colapso de la clase silenciosa (constante). | El contenido, qué servidor Muu originó el aviso, cuántas cuentas tiene el dispositivo (§6.1). |
| **Observador de red** entre el operador y el relay | Que esa IP habla con el relay, cuándo y cuánto (TLS; con HTTP/2 multiplexado los avisos individuales se distinguen mal, pero la actividad agregada sí). | Todo lo demás. |
| **Observador de red** junto al teléfono | Actividad en la conexión permanente con APNs o FCM. | A qué app o cuenta corresponde. |
| **Operador malicioso** | Todo el correo (es su servidor: está fuera de lo que este diseño puede proteger). El endpoint y las claves públicas del dispositivo. Puede mandar avisos falsos pero válidos a sus propios usuarios, y seguir mandando avisos a un dispositivo que quitó la cuenta hasta que el endpoint venza o se revoque (§10.4). Puede abusar del relay hasta el tope por clave (§10.6). | Los tokens de APNs o FCM (van sellados). Avisar a dispositivos que no se registraron con su clave. Leer correo de otros servidores. |
| **Cliente malicioso** que registra un endpoint hostil | Hacer que Muu mande **un** POST cifrado a una URL de un host de la allow-list, y más solo si demuestra que la recibe (verificación). El cuerpo no lo controla: es texto cifrado con una clave efímera del servidor. Recibir sus propios avisos en su propio endpoint. | Apuntar a hosts fuera de la allow-list, a direcciones privadas o a otros puertos (§9). Recibir avisos de cuentas a las que su sesión no accede. Superar los topes de creación. |
| **Ladrón del estado del relay** | No hay base de dispositivos. Con la clave de sellado **y** endpoints (que solo guardan los Muu, cifrados): tokens de dispositivo. Con además la clave de APNs o FCM: mandar avisos de relleno a esos dispositivos. La lista de revocación solo contiene ids aleatorios. | Correo, direcciones, hosts. Contenido de avisos pasados o futuros. |
| **Ladrón de la base de un Muu** | Lo mismo que ya implica esa base (el correo). Las suscripciones están selladas con la clave maestra; sin ella, solo el host del servicio de push. | Tokens de dispositivo. |

Residuos que se aceptan y se declaran (§21): la privacidad frente al relay es de **metadatos y de confianza**, no criptográfica; quien tenga a la vez un endpoint y la clave privada VAPID que lo autoriza puede mostrar avisos de relleno en ese teléfono; iOS no deja a la app ocultar un aviso que no supo descifrar.

## 5. Protocolo JMAP

### 5.1 Capabilities

| Capability | Valor de sesión | Notas |
|---|---|---|
| `urn:ietf:params:jmap:webpush-vapid` (RFC 9749 §3) | `{ "applicationServerKey": "<P-256 sin comprimir, base64url>" }` | Estándar, se anuncia siempre que el push esté activo. |
| `https://github.com/GrupoNU/muu/ns/push` | `{ "emailpushDraft": 6, "bodyBytes": 2048, "contentPolicy": "summary" \| "none", "noticeKinds": ["mail.returned","send.failed","session.revoked"], "pushHosts": ["relay.example.com", …], "maxSubscriptions": 2 }` | `pushHosts` es la allow-list (solo hosts), para que la app explique un rechazo antes de intentarlo. |
| La misma, por cuenta | `{ "filterConditions": ["inMailbox","inMailboxOtherThan"], "maxFilterDepth": 1, "countProperties": null, "emailProperties": ["id","threadId","mailboxIds","receivedAt","from","subject","preview","keywords","hasAttachment"] }` | Mismos nombres y semántica que el borrador -06 §2.1. |

Sin `MUU_PUSH_ENABLED`, ninguna de las dos aparece y `PushSubscription/*` responde `unknownMethod`. Los métodos `PushSubscription/get` y `/set` son de `urn:ietf:params:jmap:core`; las propiedades `emailPush`, `emailCount` y `muuNotices` exigen la capability propia en `using`.

### 5.2 El objeto `PushSubscription`

Propiedades de RFC 8620 §7.2, con las reglas que este servidor fija:

| Propiedad | Regla |
|---|---|
| `id` | Opaco, del servidor. |
| `deviceClientId` | Obligatorio, 1-255 bytes. No se confía en él para nada de seguridad; único por sesión. |
| `url` | `https://`, host en la allow-list, sin usuario, sin fragmento, ≤ 2048 bytes. Inmutable. Nunca se devuelve. |
| `keys` | **Obligatorio** (P-6): `p256dh` (65 bytes, punto validado sobre la curva) y `auth` (16 bytes). Inmutable. Nunca se devuelve. |
| `verificationCode` | Nulo al crear; el cliente lo fija con el valor recibido por push. |
| `expires` | Lo fija el servidor al vencimiento de la sesión (RFC 8620: con credenciales ligadas a una sesión no se acota; se vence con ella). El cliente puede acortarlo. |
| `types` | Tipos de `StateChange`. La app oficial manda `[]` (no quiere `StateChange` por push). |
| `emailPush` | Mapa `accountId → { filter, properties, urgency }` (borrador §5). `urgency` admite `normal` y `high`. |
| `emailCount` | Mapa `accountId → { mailboxId, property, urgency }`. `urgency` admite `very-low` y `low`. |
| `muuNotices` | Propio. Mapa `accountId → { kinds: String[] \| null }`; `null` = todos los de `noticeKinds`. |

Las claves de los tres mapas deben ser cuentas a las que **esa sesión** accede (A-M7); si la sesión pierde el acceso a una cuenta, el servidor la quita del mapa (borrador §5). `PushSubscription/get` devuelve solo las suscripciones de la misma sesión.

### 5.3 Verificación

1. `PushSubscription/set` crea la fila en estado `pending` y responde de inmediato.
2. El servidor manda **un** `PushVerification` cifrado a `url` (`Urgency: high`, `TTL: 300`), con `verificationCode` de 256 bits aleatorios. En la base se guarda solo su SHA-256.
3. Hasta que el cliente fije el código correcto no sale ningún otro pedido hacia esa URL (RFC 8620 §7.2.2, MUST).
4. Código incorrecto → `invalidProperties`. Al quinto intento fallido la suscripción se destruye.
5. Una suscripción `pending` se borra a los 15 minutos.
6. Reintentos del envío de verificación: hasta 2, solo ante error de red o 5xx, dentro de 30 s. **Nunca ante un 4xx** (RFC 9749 §6: una verificación rechazada no se reintenta).

### 5.4 VAPID

- Un par P-256 por instalación, generado en el primer arranque con push activo. La clave privada se sella con el keyring existente (`internal/crypto`).
- Cada POST lleva `Authorization: vapid t=<JWT ES256>, k=<clave pública>` (RFC 8292 §3). `aud` = el origen de la URL; `exp` = ahora + 12 h (el máximo es 24 h); `sub` solo si `MUU_PUSH_VAPID_SUBJECT` está definido (P-13). El JWT se reutiliza por origen hasta una hora antes de vencer (RFC 8292 §5 lo recomienda).
- La suscripción recuerda con qué clave se creó y se firma siempre con esa (RFC 9749 §4, MUST).
- **Rotación** (`muuctl push vapid rotate`): cambia `sessionState`; la clave vieja sigue firmando las suscripciones viejas durante `MUU_PUSH_VAPID_GRACE`; al terminar se destruyen (RFC 9749 §5). El cliente detecta el cambio en la sesión y recrea su suscripción, lo que para la app implica registrarse de nuevo en el relay con la clave nueva.

### 5.5 Cifrado, solo con la biblioteca estándar

RFC 8291 sobre RFC 8188 (`aes128gcm`), un único registro. Todo está en la biblioteca estándar de Go 1.27:

| Necesidad | Paquete |
|---|---|
| ECDH P-256 y validación del punto | `crypto/ecdh` |
| HKDF-SHA-256 | `crypto/hkdf` (estándar desde Go 1.24) |
| AES-128-GCM | `crypto/aes`, `crypto/cipher` |
| ES256 para VAPID | `crypto/ecdsa`, `crypto/sha256` (firma en formato `r‖s` de 64 bytes) |
| Aleatorio | `crypto/rand` |

No hay JWT ni JOSE en la biblioteca estándar: se arma a mano, como ya hace `internal/jmaphttp/delegated_jwt.go`. Paquete nuevo `internal/webpush`, sin dependencias nuevas, con los vectores de RFC 8291 §5 y apéndice A, RFC 8188 §3.1 y RFC 8292 §2.4 como tests. Una clave efímera y una sal nuevas por mensaje.

## 6. La carga útil

### 6.1 Sobre

El cuerpo HTTP es exactamente el mensaje `aes128gcm` de RFC 8291: cabecera de 86 bytes, texto cifrado y etiqueta de 16. El texto en claro es **un** objeto JSON en UTF-8 con `@type`. Nada más viaja: ni identificador de suscripción ni de cuenta en claro. El teléfono, que puede tener varias suscripciones (una por ingreso), prueba sus claves hasta que una descifra (máximo 16, §10.3); así ni el relay ni la plataforma aprenden cuántos ingresos hay detrás de un aviso.

### 6.2 Presupuesto de tamaño

| Límite | Valor | Fuente |
|---|---|---|
| Web Push, cuerpo que todo servicio debe aceptar | 4096 bytes | RFC 8030 §7.2 |
| Texto en claro máximo en Web Push | 3993 bytes | RFC 8291 §4; UnifiedPush AND_3.1.0 |
| APNs, JSON completo | 4096 bytes | Apple, *Generating a remote notification* |
| FCM, mensaje de datos | 4096 bytes | Firebase, `INVALID_ARGUMENT` |
| **Cuerpo de Muu (P-2)** | **2048 bytes, siempre** | — |
| → en base64url | 2731 caracteres | — |
| → JSON de APNs con su envoltura | ≈ 2,9 KB (margen ≈ 1,2 KB) | — |
| → `data` de FCM | ≈ 2,75 KB (margen ≈ 1,3 KB) | — |
| **JSON en claro disponible** | **1945 bytes** (2048 − 86 − 16 − 1 del delimitador) | — |

Relleno: tras el JSON va el delimitador `0x02` y ceros hasta completar (RFC 8188 §2). Un objeto que no entra en 1945 bytes no se manda nunca truncado a ciegas: se recorta por las reglas de §6.4.

### 6.3 Tipos

| `@type` | Clase | Origen | Cuándo |
|---|---|---|---|
| `PushVerification` | visible | RFC 8620 §7.2.2 | Al crear la suscripción. |
| `StateChange` | silencioso | RFC 8620 §7.1 | Solo si `types` no es `[]`. |
| `EmailPush` | visible | borrador §3 | Correo entregado que pasa §7. |
| `EmailCount` | silencioso | borrador §4 | El contador cambió, o cambió el conjunto vigente. |
| `MuuNotice` | visible | propio | Un hecho que no es una entrega (§6.5). |

**Tolerancia a lo desconocido (A-M9).** El cliente que recibe un `@type` que no conoce muestra un aviso genérico si la clase era visible y sincroniza; no falla ni lo descarta en silencio. El servidor se obliga a: no reutilizar jamás un `@type` ni un `kind` con otro significado; agregar propiedades sin quitar las existentes; mandar un tipo nuevo solo a una suscripción que lo pidió.

### 6.4 `EmailPush` y `EmailCount`

```json
{
  "@type": "EmailPush",
  "accountId": "a7f3",
  "state": "e:48213",
  "emailCount": { "@type": "EmailCount", "accountId": "a7f3", "count": 3,
                  "updated": "2026-12-23T14:02:11Z" },
  "emails": [
    { "id": "M9c21", "threadId": "T4410", "mailboxIds": { "b01": true },
      "receivedAt": "2026-12-23T14:02:10Z",
      "from": [{ "name": "Ana Pérez", "email": "ana@example.com" }],
      "subject": "Presupuesto revisado",
      "preview": "Hola, te paso la versión con los cambios que hablamos…",
      "keywords": {}, "hasAttachment": true }
  ],
  "muu:seq": 418,
  "muu:omitted": 0
}
```

- `emails` lleva solo las propiedades pedidas, en el orden pedido. Recortes del servidor, siempre en frontera de carácter: `from` solo el primer remitente, nombre ≤ 80 bytes; `subject` ≤ 240 bytes; `preview` ≤ 320 bytes. Lo recortado se nombra en `"muu:truncated": ["subject"]` dentro del correo.
- **Varios correos en un aviso** (borrador §3: el servidor puede combinarlos): del más nuevo al más viejo, tantos como entren enteros. Si sobran, hasta dos avisos más en el mismo ciclo; el resto se cuenta en `muu:omitted`. Esto se aparta del borrador, que manda partir sin tope: aquí el tope es la defensa contra tormentas (§7.3).
- `muu:seq` crece de a uno por suscripción en cada aviso visible. Un salto le dice al cliente que perdió avisos y debe sincronizar. No es un secreto ni una garantía de entrega.
- `EmailCount` suelto es la foto de P-9:

```json
{ "@type": "EmailCount", "accountId": "a7f3", "count": 1,
  "updated": "2026-12-23T14:09:40.120Z",
  "muu:live": ["M9c21"], "muu:liveTruncated": false }
```

  `muu:live` son los correos de esa cuenta ya avisados a esta suscripción que siguen sin leer y en su carpeta (tope 40). El teléfono quita todo aviso de esa cuenta que no esté en la lista; si `muu:liveTruncated` es verdadero, no quita nada y sincroniza. El cliente ignora un `EmailCount` cuyo `updated` no sea posterior al último procesado (borrador §4).
- El contador es de **un** buzón por cuenta (`EmailCountConfig.mailboxId`, como el borrador). El canon 08 pide "no leídos de las carpetas avisadas"; con una sola carpeta avisada (el caso por defecto) coinciden. Limitación declarada en §21.

### 6.5 `MuuNotice` y códigos estables (A-M8)

```json
{ "@type": "MuuNotice", "accountId": "a7f3", "kind": "mail.returned",
  "emails": [ { "id": "Mb7e0", "threadId": "T4410", "subject": "Presupuesto revisado" } ],
  "muu:seq": 419 }
```

| `kind` | Significado | Datos |
|---|---|---|
| `mail.returned` | Un correo pospuesto volvió a la bandeja. | `emails` (mismas propiedades que `emailPush`) |
| `send.failed` | Un envío falló de forma definitiva. | `submissionId`; el detalle por destinatario se lee de `EmailSubmission/get`, también como códigos |
| `session.revoked` | Esta sesión fue cerrada desde otro lado. | ninguno |

Reglas: un `kind` desconocido se muestra como genérico, nunca como éxito ni como error. `session.revoked` es **un indicio, no una orden**: la app contacta al servidor y borra los datos solo si el servidor responde `revoked` (M1). Un aviso nunca autoriza por sí mismo una acción destructiva.

### 6.6 Ingreso ≠ cuenta (A-M7)

Una suscripción pertenece a un ingreso y puede cubrir varias cuentas; por eso todo objeto lleva `accountId` y los tres mapas se indexan por cuenta. El teléfono identifica un aviso por (suscripción que lo descifró, `accountId`), nunca por "la cuenta del ingreso".

### 6.7 Idioma

El servidor **no manda texto de interfaz**. Manda datos (remitente, asunto) y códigos; el título y las frases los pone la app en el idioma del dispositivo. El aviso de relleno que el sistema muestra si la app no logra descifrar a tiempo usa `title-loc-key` y `loc-key` de APNs (cadenas del paquete de la app) y recursos en Android. La preferencia `language` del servidor no interviene.

### 6.8 Política del operador y contenido sensible

| `MUU_PUSH_CONTENT` | Qué viaja (siempre cifrado) |
|---|---|
| `summary` (por defecto) | Lo pedido en `properties`, con los recortes de §6.4. |
| `none` | Solo `id`, `threadId`, `mailboxIds`, `receivedAt`. La app pide el resto a su Muu con su propia sesión (M11) o muestra el aviso genérico. Las propiedades de contenido pedidas se omiten y el aviso lleva `"muu:redacted": true`. |

- La política se aplica **al enviar**, no al suscribir (consecuencia de P-3): cambiarla rige para el siguiente aviso.
- **Nunca texto en claro**, en ninguna política ni tipo.
- Mensajes cifrados (S/MIME o PGP, detectados por su tipo MIME): se omite `preview` siempre.
- Qué se muestra en la pantalla de bloqueo lo decide el sistema del teléfono (M11); el servidor entrega remitente, asunto y vista previa en campos separados para que la app pueda ocultar por partes.
- Nombre y dirección del remitente viajan separados, para que la app pueda mostrar la dirección cuando el nombre no sea de fiar.

## 7. Qué dispara un aviso y qué no

### 7.1 Regla general

Hay un candidato cuando `fetchAndStore` **crea** una fila de mensaje con `phase == PhaseIncremental`. Las otras dos fases nunca generan candidatos: es una garantía estructural, no un filtro. El candidato se evalúa por suscripción, contra el estado del store en el momento de enviar.

### 7.2 Tabla de supresión

Cada fila es un criterio de aceptación con un test que lleva su nombre.

| # | Caso | Resultado | Mecanismo |
|---|---|---|---|
| S-1 | Sincronización inicial, relleno, resync por cambio de UIDVALIDITY, carpeta nueva descubierta | **Nunca** candidato | La fase (`PhaseRecent`, `PhaseBackfill`). |
| S-2 | Fuera del filtro de la suscripción | No | `emailPush.filter`. La app arma el filtro: por defecto, solo Recibidos (A-M5); Todas/Ninguna y por carpeta son valores de ese filtro. |
| S-3 | Correo no deseado, papelera, borradores, enviados, carpeta de pospuestos | No, **aunque el filtro los nombre** | Rol del buzón (`store.RoleJunk`, `RoleTrash`, `RoleDrafts`, `RoleSent`) y `SnoozeMailboxName`. |
| S-4 | Ya leído (`$seen`) al evaluar | No | Estado del mensaje. Cubre "lo leí en otro dispositivo antes de que saliera el aviso". |
| S-5 | Borrado o movido fuera del filtro antes de enviar | No | Estado del mensaje. Cubre las reglas Sieve (que archivan antes de la entrega) y el archivado por silencio. |
| S-6 | Respuesta en una conversación silenciada | No, salvo que una de las salidas de Gmail la deje pasar | La misma `evaluateMuteHatches` del archivador, consultada de nuevo: así se suprime aunque el MOVE haya fallado o la cuenta no tenga archivo (§2). |
| S-7 | Copia propia de un envío hecho por Muu | No | Message-ID presente en los envíos de la cuenta (P-14). |
| S-8 | El mismo Message-ID ya avisado a esa suscripción en las últimas 24 h | No | Registro de avisados. Cubre `fileinto :copy`. |
| S-9 | Mensaje que reaparece porque se despertó un pospuesto | No como entrega; sí como `mail.returned` | Message-ID de un pospuesto despertado en los últimos 10 min. Resuelve la carrera de §2. |
| S-10 | Fecha interna más vieja que `MUU_PUSH_FRESH_WINDOW` (10 min) | Sin aviso individual: **un** resumen por cuenta y ciclo (P-15) | Fecha interna. Cubre la caída de `muud`, el watcher mudo y el relay caído. |
| S-11 | Fecha interna más vieja que `MUU_PUSH_CATCHUP_MAX_AGE` (24 h) | Sin aviso; solo se actualiza el contador | Idem. Cubre importaciones y cuentas reactivadas. |
| S-12 | Una pasada trae más de `MUU_PUSH_BULK_THRESHOLD` (20) mensajes a un buzón | Un resumen: el más nuevo y `muu:omitted` | Tamaño del lote. Cubre migraciones con fecha actual. |
| S-13 | Cuenta suspendida, deshabilitada o en borrado | Nada; sus suscripciones ya no existen | Contrato con M1 (§12). |
| S-14 | Suscripción no verificada, vencida, o sesión cerrada | Nada | Estado de la suscripción; la sesión se consulta en cada envío. |
| S-15 | Presupuesto de avisos de la suscripción agotado | Se retiene y se junta con el siguiente; nunca se descarta en silencio | Cubo de fichas: ráfaga de 10, una ficha cada 10 s. |

Lo que **sí** avisa y conviene decir: todo correo sin leer que llega a Recibidos, incluidas listas y boletines (Gmail avisa solo "Principal"; las categorías son de la fase de IA); una respuesta a un hilo silenciado dirigida solo al usuario; el correo que uno se manda desde otro cliente.

### 7.3 Pospuestos y envíos fallidos

- `wakeMessage`, al terminar bien, registra un candidato `mail.returned` con el mensaje nuevo. Avisa **aunque esté leído**: es lo que el usuario pidió, y el canon 08 lo confirma ("a reminder arrives when a snoozed email reaches the specified time").
- `failPermanently` registra un candidato `send.failed`.
- Ambos pasan por S-13, S-14 y S-15, y solo llegan a las suscripciones que los pidieron en `muuNotices`.

### 7.4 Descartar al leer en otro lado, e insignia

- Cuando la cuenta cambia (la señal existente del broker, con P-17), se marca "contador sucio" en sus suscripciones con `emailCount`. Tras `MUU_PUSH_SILENT_MIN_INTERVAL` (30 s) se manda un `EmailCount` con la foto de §6.4, solo si el número o el conjunto vigente cambiaron respecto de lo último enviado. El borrador pide esperar "unos segundos" y mandar al final el último valor.
- **Android:** mensaje de datos de prioridad normal; el servicio de la app quita los avisos sin tocar la red. Con el teléfono dormido puede demorarse hasta que despierte.
- **iOS, con sus límites, sin adornos:**
  - Quitar un aviso ya mostrado exige que la app o su extensión **se ejecuten**. La extensión solo corre con avisos visibles; para un cambio silencioso hace falta un push de fondo.
  - Apple trata el push de fondo como de baja prioridad, no garantiza la entrega y pide no mandar más de "dos o tres por hora". Si el usuario cerró la app a la fuerza, se descarta.
  - Por lo tanto, en iOS el descarte y la baja de la insignia son **de mejor esfuerzo**. La insignia se corrige con certeza en dos momentos: en el siguiente aviso visible (la extensión fija el número absoluto que trae `emailCount`) y al abrir la app.
  - El relay limita la clase silenciosa hacia APNs a 3 por hora por dispositivo y responde 429 con `Retry-After`; como es una foto, `muud` manda la más nueva cuando puede.
  - Con el teléfono sin conexión, lo documentado históricamente es que APNs conserva un solo aviso por app (no verificado en vivo, §23): al volver puede llegar solo el último, y `muu:seq` le indica a la app que debe sincronizar.

## 8. Entrega durable

### 8.1 Tablas y recorrido

```
fetchAndStore ─(misma transacción que el mensaje)→ push_candidates [held]
commitBatch termina (hilos + silencio) ──────────→ push_candidates [ready]
evaluador: por cada suscripción activa de la cuenta, §7 → push_pending
emisor: por suscripción, arma y cifra → POST → 2xx: borra push_pending, anota push_alerted
```

- El candidato se inserta **en la misma transacción** que la fila del mensaje: si el proceso muere entre insertar y evaluar, el aviso no se pierde. Nace `held` porque todavía no se sabe a qué hilo pertenece ni si el silencio lo archivará; pasa a `ready` cuando `commitBatch` termina. Un `held` de más de 30 s (el proceso murió en el medio) se promueve solo: la evaluación mira el estado real.
- No se escriben candidatos para cuentas sin suscripciones activas (conjunto en memoria, refrescado cada 5 s y al crear una suscripción). Una instalación sin app no paga nada.
- El evaluador y el emisor se despiertan por señal en proceso; un barrido cada 5 s es la red de seguridad.
- El emisor toma una suscripción con `FOR UPDATE SKIP LOCKED`: un solo envío en curso por suscripción, en orden. Una suscripción que falla no frena a las demás; varios dispositivos de una persona son colas independientes.

### 8.2 Cabeceras por clase

| | Visible | Silencioso |
|---|---|---|
| Contenido | `EmailPush`, `MuuNotice`, `PushVerification` | `EmailCount`, `StateChange` |
| `Urgency` | `high` (`normal` si la suscripción lo pidió) | `low` |
| `TTL` | `MUU_PUSH_ALERT_TTL` (48 h); verificación: 300 s | `MUU_PUSH_SILENT_TTL` (24 h) |
| `Topic` | ninguno (P-8) | constante por suscripción: 22 caracteres base64url derivados de un secreto de la fila |
| Juntado | por ciclo, dentro de un `EmailPush` | por nivel: siempre la última foto |
| `Content-Type` / `Content-Encoding` | `application/json` / `aes128gcm` | igual |

### 8.3 Respuestas del servicio de push

| Respuesta | Acción |
|---|---|
| 200-299 | Entregado al servicio. (201 es lo normal; UnifiedPush pide aceptar todo el rango.) |
| 404, 410 | **Destruir la suscripción.** RFC 8030 §7.3: 404 es una suscripción vencida; APNs y Apple Web Push usan 410. |
| 400, 401, 403, 413 | Error nuestro o de configuración: no se reintenta ese envío, se registra con el código, y la suscripción pasa a `suspended` tras 5 seguidos. Una verificación con 403 no se reintenta (RFC 9749). |
| 429 | Respetar `Retry-After` (tope 1 h) y **bajar la frecuencia** hacia ese origen (RFC 8620 §7.2, MUST). |
| 5xx, error de red, tiempo agotado (10 s) | Reintento con espera creciente. |
| Redirección | No se sigue nunca; cuenta como error 4xx. |

Espera creciente por suscripción: 5 s, 15 s, 1 min, 5 min, 15 min, 1 h (tope), con ±20 % de azar. **Interruptor por origen:** tras 5 fallos seguidos de red o 5xx hacia un mismo host, ese host se pausa 30 s (creciente hasta 5 min) y se prueba con un solo pedido; al volver, la concurrencia hacia el host sube de a poco (máximo 8 pedidos a la vez). Una suscripción que falla sin pausa durante `MUU_PUSH_DEAD_AFTER` (30 días) se destruye.

### 8.4 Escenarios

| Escenario | Qué pasa |
|---|---|
| `muud` se reinicia | Todo está en PostgreSQL. Un envío en curso puede repetirse (entrega "al menos una vez"); el teléfono no duplica porque el identificador del aviso es el `id` del correo. |
| `muud` cae una hora | Al volver, la pasada de reconexión trae el correo como `PhaseIncremental`; por S-10 sale un resumen por cuenta. |
| El relay cae horas | Lo pendiente espera en `push_pending`. El interruptor evita miles de tiempos agotados. Al volver, lo atrasado sale como resumen (S-10) y lo de más de un día solo como contador (S-11). Nada se duplica. |
| El teléfono está apagado días | Decide APNs o FCM según el `TTL`. FCM guarda hasta 100 mensajes no colapsables y después avisa a la app que hubo descarte; la app sincroniza. |
| El usuario quitó la cuenta sin conexión | El relay rechaza el endpoint revocado con 404 y `muud` destruye la suscripción (§10.4). |

### 8.5 Presupuesto de latencia

| Tramo | Objetivo | Estado |
|---|---|---|
| Entrega IMAP → fila en el store | ≈ 500 ms de mediana | **medido** (watcher contra Dovecot real; SSE de punta a punta 671-942 ms) |
| Fila → candidato `ready` → cifrado → POST aceptado | p95 ≤ 500 ms | a medir (AC de P4) |
| Dentro del relay (verificar, abrir, APNs o FCM) | p95 ≤ 300 ms | a medir (AC de R2/R3) |
| APNs o FCM → teléfono | fuera de nuestro control | a medir en dispositivos (§19) |
| **Entrega SMTP → aviso visible, buena red** | **p50 ≤ 2 s, p95 ≤ 5 s** | meta del hito |

No se agrega ninguna demora de juntado a los avisos visibles: el debounce del watcher (150 ms, tope 2 s) ya agrupa las ráfagas.

## 9. SSRF, allow-list y cuotas

### 9.1 Allow-list

`MUU_PUSH_ALLOW`, lista separada por comas. Por defecto, `@relay`.

| Entrada | Significado |
|---|---|
| `@relay` | El relay del publicador (host fijado en cada release). |
| `@webpush` | Los servicios Web Push de los navegadores (lista en código, §11). Exige `MUU_PUSH_VAPID_SUBJECT`. |
| `nombre=host` | Un host exacto, puerto 443. |
| `nombre=*.sufijo` | Cualquier subdominio. |
| `nombre=host:puerto` | Otro puerto, explícito. |
| `…;private` | Permite que ese host resuelva a una dirección privada (un distribuidor UnifiedPush en la red interna). Decisión explícita del operador, anotada en el log de arranque. |

`nombre` es la etiqueta de métricas; nunca se usa un host como etiqueta.

### 9.2 Reglas de conexión (`internal/netguard`, P-16)

- Al **crear**: esquema `https`, host en la lista, puerto permitido, sin usuario ni fragmento. Fallo → `invalidProperties` sobre `url`.
- Al **conectar**, cada vez: se resuelve el nombre, se vetan **todas** las direcciones devueltas con los rangos actuales (`forbiddenPrefixes` más loopback, privados, enlace local, CGNAT, NAT64…) y se marca la dirección vetada, sin segunda resolución (protección contra DNS rebinding, igual que hoy el proxy de imágenes).
- **Sin redirecciones** (UnifiedPush SERV_1.2.0 lo exige), sin `http`, TLS 1.2 o superior con verificación normal.
- Respuesta: se leen como máximo 4 KiB y se descartan; el cuerpo de la respuesta nunca llega al cliente JMAP.
- El cliente HTTP de push es propio (HTTP/2 permitido); no comparte transporte con el proxy de imágenes.
- La URL completa **nunca se escribe en un log** ni en una métrica: solo el nombre de la entrada.

### 9.3 Cuotas (RFC 8620 §8.6: limitar cantidad y ritmo de creación)

| Límite | Valor por defecto |
|---|---|
| Suscripciones por sesión | 2 (una, más la de recambio) |
| Suscripciones por cuenta | `MUU_PUSH_MAX_SUBSCRIPTIONS_PER_ACCOUNT` = 20 |
| Creaciones | 5 por hora por sesión, 20 por hora por cuenta → `rateLimit` |
| Verificaciones salientes | 30 por minuto por host de destino y por cuenta |
| Avisos visibles | ráfaga de 10, una ficha cada 10 s, por suscripción (S-15) |
| Avisos silenciosos | uno cada 30 s por suscripción |

## 10. El relay (M3)

Binario `cmd/muu-relay`, paquete `internal/relay`. Un test de arquitectura fija que **no importa** `internal/store`, `internal/jmap*`, `internal/sync` ni `internal/imap`: el relay no contiene código de correo.

### 10.1 El endpoint sellado

```
https://relay.example.com/p/v1/<kid>.<base64url( nonce(12) ‖ AES-256-GCM(clave[kid], datos) )>
```

`datos`: versión, plataforma (`apns`, `apns-sandbox`, `fcm`), índice de app (qué identificador de paquete o proyecto), vencimiento, id de registro (16 bytes aleatorios), clave pública VAPID autorizada (65 bytes) y el token del dispositivo. Resultado: entre 250 y 450 caracteres. Vence a los `RELAY_ENDPOINT_LIFETIME` (90 días); la app renueva a los 30 creando una suscripción nueva. Las claves de sellado van en un keyring con `kid`: rotar es agregar una clave y retirar la vieja pasado el plazo de vida.

**Cómo se ata un token a una clave VAPID sin cuentas:** la clave va dentro de la cápsula. Un pedido se acepta solo si trae un JWT VAPID válido firmado por **esa** clave. Es la "suscripción restringida" de RFC 8292 §4, sin tabla.

### 10.2 API de entrega (la usa `muud`; es Web Push estándar)

`POST /p/v1/<cápsula>` con `TTL` (obligatorio), `Urgency`, `Topic` (opcional), `Content-Encoding: aes128gcm`, `Authorization: vapid t=…, k=…`, y un cuerpo de hasta `RELAY_MAX_BODY` (2048) bytes.

Orden de las comprobaciones, de la más barata a la más cara: tamaño y cabeceras → abrir la cápsula → vencimiento → lista de revocación → `k` igual a la clave sellada → lista de claves bloqueadas → JWT (firma ES256, `aud` exactamente igual al origen del relay, `exp` en el futuro y a no más de 24 h, tolerancia de reloj de 60 s; se cachea el resultado por JWT) → límites → APNs o FCM.

| Respuesta | `code` | Cuándo |
|---|---|---|
| 201 | — | APNs o FCM aceptó. |
| 400 | `relay.bad_request` | Falta `TTL`, codificación distinta de `aes128gcm`, cabecera inválida. |
| 401 | `relay.vapid_missing` | Sin `Authorization`. |
| 403 | `relay.vapid_invalid` · `relay.key_mismatch` · `relay.key_blocked` | JWT inválido; clave distinta de la sellada; clave bloqueada por abuso. |
| 404 | `relay.endpoint_unknown` | Cápsula ilegible, vencida o revocada. Un solo código, para no dar un oráculo. |
| 410 | `relay.device_gone` | La plataforma dice que el token ya no sirve. |
| 413 | `relay.too_large` | Cuerpo mayor que el tope. |
| 429 | `relay.rate_limited` | Tope por endpoint o por clave, o 429 de la plataforma. Con `Retry-After`. |
| 502 | `relay.provider_error` | La plataforma respondió algo inesperado. |
| 503 | `relay.unavailable` | Plataforma caída o relay saturado. Con `Retry-After`. |

Los errores son `application/problem+json` con `code` estable (A-M8). `muud` decide por el número de estado; el `code` es para diagnóstico.

### 10.3 Registro, con prueba de posesión (lo usa la app)

1. `POST /v1/registrations` `{ platform, app, token, vapidKey }` → `202 { ts }`. El relay manda al token un push **silencioso** (fondo en APNs, datos de prioridad normal en FCM) con `{"muu":{"v":1,"c":"<desafío>"}}`. El desafío es `HMAC(clave del relay, plataforma‖app‖token‖vapidKey‖ts)`: el relay no guarda nada.
2. La app, que está en primer plano, lo recibe y hace `POST /v1/registrations/confirm` con los mismos datos, `ts` y el desafío → `200 { endpoint, expiresAt, revokeToken }`. El `ts` vale 10 minutos.
3. `DELETE /v1/registrations` `{ endpoint, revokeToken }` → el id de registro entra en la lista de revocación hasta su vencimiento.

El desafío es silencioso a propósito: quien conozca un token ajeno no puede hacer aparecer nada en ese teléfono llamando a este punto. Límites: por IP y por token. Tope de 16 registros vivos por token; no se puede contar sin estado, así que lo impone la app y lo acota el vencimiento.

### 10.4 Revocación

Único estado compartido: `(sha256(id de registro), vence)`. Sin tokens, sin claves, sin IPs. Con una sola instancia, un archivo de solo agregar; con varias, una tabla en PostgreSQL consultada cada 30 s y cacheada en memoria (el camino de entrega no toca la base). Existe por un caso concreto: el usuario quita la cuenta sin conexión, el `PushSubscription/set destroy` no llega nunca y el servidor seguiría avisando a un teléfono que ya no puede descifrar, donde iOS mostraría el aviso de relleno. La app revoca en el relay cuando recupera la conexión, y el siguiente envío de `muud` recibe 404.

### 10.5 APNs y FCM

**APNs** (HTTP/2 con TLS 1.2 o superior, `api.push.apple.com:443`; `api.sandbox.push.apple.com` para builds de desarrollo):

| Aspecto | Regla |
|---|---|
| Autenticación | Por token: clave `.p8`, ES256, `kid` = id de clave, `iss` = id de equipo. El token se renueva cada 50 minutos: Apple rechaza los de más de una hora y penaliza renovar más de una vez cada 20 minutos. |
| Clase visible | `apns-push-type: alert`, `apns-priority: 10`; carga `{"aps":{"alert":{"title-loc-key":"…","loc-key":"…"},"mutable-content":1,"sound":"default"},"muu":{"v":1,"m":"<cuerpo en base64url>"}}`. `mutable-content` y una alerta visible son la condición para que corra la extensión. |
| Clase silenciosa | `apns-push-type: background`, `apns-priority: 5` (con 10 es un error); carga `{"aps":{"content-available":1},"muu":{…}}`. |
| `TTL` → `apns-expiration` | ahora + TTL; 0 = un solo intento, sin guardar. |
| `Topic` → `apns-collapse-id` | Como máximo 64 bytes; el `Topic` de Web Push tiene 32 caracteres. |
| 410 `Unregistered` / `ExpiredToken`; 400 `BadDeviceToken` / `DeviceTokenNotForTopic` | → 410 a `muud`. Apple pide no reintentar ninguno. |
| 403 `ExpiredProviderToken` / `InvalidProviderToken` | Renovar el token o pasar a la clave secundaria; alerta; 503 a `muud`. |
| 429 `TooManyRequests`; 500; 503 | → 429 o 503 con `Retry-After`. |
| Conexiones | Persistentes y reutilizadas; PING tras una hora sin uso; varias conexiones si el volumen lo pide. |
| Rotación de claves | Apple permite dos claves de equipo por entorno: se agrega la nueva, se conmuta, se revoca la vieja. El relay acepta una principal y una secundaria. |

**FCM** (`POST https://fcm.googleapis.com/v1/projects/<proyecto>/messages:send`, alcance OAuth `https://www.googleapis.com/auth/firebase.messaging`):

| Aspecto | Regla |
|---|---|
| Autenticación | Token de acceso obtenido con la cuenta de servicio (JWT RS256), hecho con la biblioteca estándar. Dos credenciales configurables para rotar. |
| Mensaje | **Solo `data`** (`{"v":"1","m":"<base64url>"}`), sin bloque `notification`: así el servicio de la app siempre se ejecuta y descifra. |
| Clase visible | Prioridad `HIGH`. FCM exige que termine en un aviso visible; si no, tras observar 7 días, baja la prioridad de esa instalación. Por eso la app siempre muestra algo. |
| Clase silenciosa | Prioridad `NORMAL` y `collapse_key` constante (FCM admite 4 claves por dispositivo: se usa una). |
| `TTL` | Hasta 2.419.200 s (4 semanas). |
| `UNREGISTERED` (404), `SENDER_ID_MISMATCH` (403) | → 410. |
| `QUOTA_EXCEEDED` (429) | → 429; espera inicial de al menos un minuto si no hay `Retry-After`. |
| `UNAVAILABLE` (503), `INTERNAL` (500) | → 503. |
| Cuotas | 600.000 mensajes por minuto por proyecto; 240 por minuto y 5.000 por hora a un mismo dispositivo. |

### 10.6 Abuso

| Límite (por instancia, en memoria) | Valor por defecto |
|---|---|
| Avisos visibles por endpoint | ráfaga de 20, 60 por hora |
| Avisos silenciosos por endpoint | 12 por hora (3 hacia APNs) |
| Pedidos por clave VAPID | 5 por segundo sostenidos, ráfaga de 300: con los supuestos de §10.7, unos 8.000 dispositivos activos por servidor (el tope de uso razonable, D-P3) |
| Registro | 10 por hora por IP, 6 por hora por token |
| Global | concurrencia acotada; pasado el tope, 503 |

- Una clave abusiva entra en `RELAY_DENY_KEYS_FILE` y recibe `relay.key_blocked`.
- El relay del publicador solo puede alcanzar instalaciones de **la app del publicador**: los tokens de cualquier otra app son rechazados por la plataforma. No sirve como infraestructura de push para terceros.
- Los límites son por instancia; con N instancias el tope real es hasta N veces mayor. Se acepta.

### 10.7 Operación

- **Sin estado en el camino de entrega:** cualquier instancia atiende cualquier pedido. Dos instancias en dos zonas, detrás de un balanceador.
- **Metas:** disponibilidad mensual del 99,9 % en la aceptación de avisos; p95 agregado ≤ 300 ms. Una caída breve demora y no pierde, porque la cola es de `muud`.
- **Monitoreo y alertas:** tasa de errores por plataforma y razón; errores de credencial de proveedor (alerta inmediata); edad del token de proveedor; vencimiento de certificados; saturación; un sondeo de punta a punta contra un dispositivo de prueba.
- **Qué registra:** contadores agregados. Nunca la ruta del pedido (contiene la cápsula), ni tokens, ni claves VAPID completas. Las IP viven solo en los contadores de límite en memoria; lo que quede escrito es parte de D-P4.
- **Capacidad** (estimaciones: 40 avisos visibles y 10 silenciosos por dispositivo y día, ≈ 6 KB de tráfico total por aviso; nada de esto está medido):

| Dispositivos | Avisos por día | Promedio por segundo | Tráfico por mes |
|---|---|---|---|
| 1.000 | 50.000 | 0,6 | ≈ 9 GB |
| 10.000 | 500.000 | 6 | ≈ 90 GB |
| 100.000 | 5 millones | 58 (picos ≈ 300) | ≈ 900 GB |
| 1.000.000 | 50 millones | 580 (picos ≈ 3.000) | ≈ 9 TB |

  El costo de CPU es menor (una verificación ECDSA cacheada y un descifrado AES por aviso): dos instancias chicas cubren holgadamente los tres primeros escalones. El primer límite externo es la cuota de FCM (10.000 por segundo) y el costo real es el ancho de banda, consecuencia directa de P-2.

### 10.8 Relay propio, UnifiedPush y continuidad

- **Builds comunitarios.** Quien compila su propia app tiene su propio identificador y sus propias claves de APNs y FCM, y corre su propio `muu-relay` con ellas: el del publicador no puede avisarle a su app aunque quisiera. El operador agrega ese host a `MUU_PUSH_ALLOW`. La guía va en `deploy/README.md`.
- **UnifiedPush, sin relay.** En Android, la app recibe de su distribuidor un endpoint Web Push y lo usa directamente como `url`. `muud` manda el mismo cuerpo cifrado (RFC 8291 es obligatorio en UnifiedPush; VAPID es opcional). No intervienen el publicador ni Google. El operador debe permitir el host del distribuidor.
- **Si el relay se discontinúa.** Los avisos de la app oficial dejan de llegar: las claves de APNs y FCM son del publicador y no hay forma técnica de evitarlo. Lo que sí se diseña: (1) `GET /v1/status` devuelve, y toda respuesta puede llevar, una fecha de retiro (`Sunset`, RFC 8594); `muud` la expone como métrica y en el log, y la app la muestra; (2) con la app abierta todo sigue funcionando por la conexión directa de JMAP; (3) en Android queda UnifiedPush; (4) el relay es software libre y el traspaso a otro operador es un traspaso de la app en las tiendas; (5) el compromiso de aviso previo es D-P3.

### 10.9 Declaración de privacidad (borrador; la firma es D-P4)

> El relay recibe avisos cifrados que no puede leer y los entrega al servicio de notificaciones de tu teléfono. No guarda una lista de dispositivos, direcciones de correo ni servidores. Para funcionar ve la dirección IP del servidor de correo que envía cada aviso, y el momento en que lo envía. No conserva esas direcciones más allá de lo necesario para limitar abusos, y no las comparte.

## 11. ¿Sirve para Web Push en la PWA?

Sí, sin cambios de diseño; no se planifica aquí.

| Requisito de un navegador | Estado |
|---|---|
| `applicationServerKey` para `pushManager.subscribe` | Es la clave de la capability `webpush-vapid` (§5.1). |
| RFC 8030, 8291 y 8292 | Es exactamente lo que `muud` emite. |
| Cuerpo ≤ 4096 bytes | 2048. |
| Mostrar siempre un aviso (Safari retira el permiso si no) | Una suscripción de navegador pide solo `emailPush` y `muuNotices`, con `types: []` y sin `emailCount`: nunca recibe la clase silenciosa. |
| Hosts | Preset `@webpush`. Apple pide permitir `*.push.apple.com`; los demás hosts están en §23. |
| `sub` en VAPID | `MUU_PUSH_VAPID_SUBJECT`, obligatorio con `@webpush`. |
| Sesión | Necesita la sesión de navegador de la fase C de credenciales (P-5). Con Basic no hay suscripción. |

Falta, fuera de alcance: el manejador `push` del service worker, la interfaz y la decisión de producto.

## 12. Contrato con M1

Lo que M2 necesita de `L2-device-sessions.md`, y nada más. M2 no especifica sesiones.

| # | M2 necesita | Para qué |
|---|---|---|
| C-1 | **Un id de sesión estable** (el de la familia, que no cambia cuando rota el refresh token), visible en `Identity`. | Clave foránea de `push_subscriptions`; "las suscripciones de la misma credencial" de RFC 8620 §7.2.1. |
| C-2 | **El tipo de sesión** (`device`, `browser`, `delegated`). | P-5: solo `device` (y luego `browser`) puede suscribirse. |
| C-3 | **Un alcance `push`**, negado por defecto (A-M10). Sin él, `PushSubscription/get` y `/set` responden `forbidden`. El nombre exacto lo fija M1. | Que un cliente futuro pueda recibir menos. |
| C-4 | **La lista de cuentas a las que la sesión accede** y un aviso cuando cambia (A-M7). | Validar las claves de `emailPush`, `emailCount` y `muuNotices`; quitar una cuenta del mapa. |
| C-5 | **El vencimiento absoluto de la sesión**, si lo hay. | `expires` de la suscripción. |
| C-6 | **Un gancho "la sesión terminó"**, con motivo (`user`, `remote_wipe`, `reuse_detected`, `account_suspended`, `account_deleted`, `credential_revoked`, `expired`), invocado **antes** de borrar la sesión y en todos los caminos. | Destruir las suscripciones (RFC 8620: MUST). Con `remote_wipe` y `user`, `muud` intenta antes un último `MuuNotice` `session.revoked` con un tope de 5 s que nunca frena la revocación. |
| C-7 | **Una consulta barata "¿la sesión N sigue viva?"**. | El emisor la hace en cada envío: cierra la carrera entre revocar y enviar. |
| C-8 | M2 ofrece a M1 `SubscriptionSummary(sessionID)`: si hay avisos activos, el nombre del servicio y el último envío exitoso. | La página "Tus dispositivos". |
| C-9 | **Decisión de M1 que M2 necesita conocer:** si la extensión de notificaciones de iOS puede usar la sesión (clave DPoP compartida con la extensión) o necesita un token de alcance mínimo para leer un correo por id. | La política `none` (§6.8) depende de que la app pueda pedir el contenido a su Muu. |

Segunda red, independiente del gancho: la clave foránea es `ON DELETE CASCADE`. El test de mutación de C-6 quita la llamada al gancho y debe fallar aunque exista el `CASCADE`, porque M1 puede marcar una sesión como revocada sin borrarla.

## 13. Migraciones

Una migración. Número propuesto: **`0018_push.sql`**, dejando `0017` a M1, como ya se hizo con 0012 y 0013; lo confirma quien integre.

| Tabla | Columnas principales |
|---|---|
| `push_vapid_keys` | `id`, `public_key`, `private_key_sealed`, `state` (`active`, `retiring`, `retired`), `created_at`, `retire_after`. Como máximo una `active` (índice único parcial). |
| `push_subscriptions` | `id`, `session_id` (FK a la tabla de M1, `ON DELETE CASCADE`), `device_client_id`, `service` (nombre de la entrada de la allow-list), `secret_sealed` (url + `p256dh` + `auth` + secreto del `Topic`, sellados con AAD = id), `vapid_key_id`, `state` (`pending`, `active`, `suspended`), `verification_hash`, `verify_attempts`, `expires_at`, `types`, `email_push` y `email_count` y `notices` (jsonb), `seq`, `last_count` (jsonb), `count_dirty_at`, `state_dirty_at`, `last_silent_at`, `failures`, `failing_since`, `next_attempt_at`, `last_success_at`, `created_at`. |
| `push_subscription_accounts` | `subscription_id`, `account_id` (FK a `accounts`, `ON DELETE CASCADE`). Índice por cuenta: "¿quién quiere avisos de la cuenta N?". |
| `push_candidates` | `id`, `account_id`, `kind` (`delivery`, `notice`), `notice_kind`, `message_id`, `mailbox_id`, `batch_size`, `state` (`held`, `ready`), `created_at`. |
| `push_pending` | `id`, `subscription_id`, `account_id`, `kind`, `notice_kind`, `message_id`, `rfc_message_id`, `internal_date`, `created_at`. Único por (suscripción, tipo, mensaje). |
| `push_alerted` | `subscription_id`, `account_id`, `message_id`, `rfc_message_id`, `alerted_at`. Se borra al dejar de estar vigente o a los 7 días. |

- Tablas nuevas, vacías: la migración es inmediata también sobre un store poblado.
- **Borrado seguro** (RFC 8620 §7.2): destruir es `DELETE`, y lo secreto estaba sellado; lo que quede en WAL o en un backup es ilegible sin la clave maestra.
- Rotar la clave maestra debe reescribir `secret_sealed` y `private_key_sealed` (`Keyring.Rotate`).
- La migración `down` borra las seis tablas.

## 14. Configuración

**`muud`**

| Variable | Por defecto | Significado |
|---|---|---|
| `MUU_PUSH_ENABLED` | ver D-P1 | Activa las capabilities, los métodos y los trabajadores. |
| `MUU_PUSH_ALLOW` | `@relay` | Allow-list (§9.1). |
| `MUU_PUSH_CONTENT` | `summary` | `summary` o `none` (§6.8). |
| `MUU_PUSH_VAPID_SUBJECT` | vacío | `mailto:` o `https:` de contacto; obligatorio con `@webpush`. |
| `MUU_PUSH_VAPID_GRACE` | `720h` | Vida de la clave vieja tras rotar. |
| `MUU_PUSH_MAX_SUBSCRIPTIONS_PER_ACCOUNT` | `20` | §9.3. |
| `MUU_PUSH_FRESH_WINDOW` | `10m` | S-10. |
| `MUU_PUSH_CATCHUP_MAX_AGE` | `24h` | S-11. |
| `MUU_PUSH_BULK_THRESHOLD` | `20` | S-12. |
| `MUU_PUSH_ALERT_TTL` | `48h` | `TTL` de la clase visible. |
| `MUU_PUSH_SILENT_TTL` | `24h` | `TTL` de la clase silenciosa. |
| `MUU_PUSH_SILENT_MIN_INTERVAL` | `30s` | Espera antes de un `EmailCount`. |
| `MUU_PUSH_SEND_TIMEOUT` | `10s` | Por pedido. |
| `MUU_PUSH_WORKERS` | `8` | Envíos simultáneos. |
| `MUU_PUSH_DEAD_AFTER` | `720h` | Fallo continuo tras el cual se destruye una suscripción. |

Validación al arrancar: push activo con `MUU_SYNC_WATCHER=0` es un aviso en el log (los avisos saldrían con hasta 15 min de demora, la del reconciler); `@webpush` sin `MUU_PUSH_VAPID_SUBJECT` es un error.

**`muu-relay`**

| Variable | Por defecto | Significado |
|---|---|---|
| `RELAY_ADDR` | `:8080` | Escucha. |
| `RELAY_PUBLIC_URL` | — (obligatoria) | Origen público: es el `aud` exigido y el prefijo de los endpoints. |
| `RELAY_SEAL_KEYS_FILE` | — (obligatoria) | Keyring `kid:clave`; la primera sella, todas abren. |
| `RELAY_MAC_KEY_FILE` | — (obligatoria) | Desafíos y tokens de revocación. |
| `RELAY_ENDPOINT_LIFETIME` | `2160h` | Vida de un endpoint. |
| `RELAY_MAX_BODY` | `2048` | Tope del cuerpo. |
| `RELAY_APNS_TEAM_ID`, `RELAY_APNS_KEY_ID`, `RELAY_APNS_KEY_FILE`, `RELAY_APNS_TOPICS` | — | Credencial y apps de APNs; `…_SECONDARY_…` para rotar. |
| `RELAY_FCM_PROJECT_ID`, `RELAY_FCM_CREDENTIALS_FILE` | — | Proyecto y cuenta de servicio; `…_SECONDARY_…` para rotar. |
| `RELAY_DENY_KEYS_FILE` | vacío | Claves VAPID bloqueadas. |
| `RELAY_REVOCATIONS_FILE` / `RELAY_DATABASE_URL` | archivo local | Lista de revocación: archivo (una instancia) o PostgreSQL (varias). |
| `RELAY_SUNSET` | vacío | Fecha de retiro anunciada. |
| `RELAY_LIMIT_*` | §10.6 | Límites. |
| `RELAY_TRUSTED_PROXIES` | vacío | Para la IP real detrás del balanceador. |
| `RELAY_METRICS_ADDR`, `RELAY_METRICS_TOKEN_FILE` | — | Métricas en un puerto aparte, nunca expuesto. |

Ninguna clave va en una variable: todas se leen de archivo.

## 15. Métricas y auditoría

**`muud`** (mismo exportador propio, sin dependencias nuevas; etiquetas siempre acotadas):

| Métrica | Etiquetas |
|---|---|
| `muu_push_subscriptions` | `state`, `service` |
| `muu_push_sent_total` | `class`, `service`, `result` (`ok`, `gone`, `rejected`, `rate_limited`, `error`) |
| `muu_push_suppressed_total` | `reason` (una por fila de §7.2) |
| `muu_push_latency_seconds` (histograma: candidato → aceptado) | `class` |
| `muu_push_pending` y `muu_push_oldest_pending_seconds` | — |
| `muu_push_origin_breaker_open` | `service` |
| `muu_push_verifications_total` | `result` |
| `muu_push_subscriptions_destroyed_total` | `reason` (`client`, `gone`, `session_ended`, `expired`, `dead`, `vapid_rotated`, `verify_failed`) |
| `muu_push_relay_sunset_timestamp_seconds` | `service` |

Alertas sugeridas: `muu_push_oldest_pending_seconds > 600`; interruptor abierto más de 15 min; fecha de retiro presente.

**Auditoría:** `account_audit` recibe `push.subscribe`, `push.verify`, `push.destroy` (con motivo) y `push.vapid.rotate`, con la cuenta, la sesión y el nombre del servicio. Nunca la URL ni las claves.

**`muu-relay`:** `relay_requests_total{result}`, `relay_provider_requests_total{provider,result,reason}`, `relay_provider_latency_seconds{provider}`, `relay_rate_limited_total{scope}`, `relay_registrations_total{platform,result}`, `relay_revocations`, `relay_provider_token_age_seconds{provider}`, `relay_build_info`. Ninguna etiqueta deriva de un pedido (ni clave, ni token, ni IP).

## 16. Ejemplos de wire

**Crear la suscripción** (app → `muud`):

```json
{ "using": ["urn:ietf:params:jmap:core", "https://github.com/GrupoNU/muu/ns/push"],
  "methodCalls": [["PushSubscription/set", { "create": { "s1": {
    "deviceClientId": "b3c1f0…",
    "url": "https://relay.example.com/p/v1/k2.Qm9…",
    "keys": { "p256dh": "BNcR…", "auth": "tBHI…" },
    "types": [],
    "emailPush": { "a7f3": {
      "filter": { "inMailbox": "b01" },
      "properties": ["id","threadId","mailboxIds","receivedAt","from","subject","preview"],
      "urgency": "high" } },
    "emailCount": { "a7f3": { "mailboxId": "b01", "property": "unreadEmails", "urgency": "low" } },
    "muuNotices": { "a7f3": { "kinds": null } }
  } } }, "c1"]] }
```

Respuesta: `{"created":{"s1":{"id":"P41","keys":null,"expires":null}}}`. Después: `{"update":{"P41":{"verificationCode":"…"}}}`.

**El aviso** (`muud` → relay):

```
POST /p/v1/k2.Qm9… HTTP/2
Host: relay.example.com
Authorization: vapid t=<JWT>, k=<clave pública VAPID>
Content-Type: application/json
Content-Encoding: aes128gcm
TTL: 172800
Urgency: high
Content-Length: 2048

<2048 bytes>
```

Contenido del JWT: `{"aud":"https://relay.example.com","exp":1798034531}`.

**Relay → APNs:**

```
POST /3/device/00fc13ad… HTTP/2
authorization: bearer <token de proveedor>
apns-push-type: alert
apns-priority: 10
apns-topic: com.example.muu
apns-expiration: 1798164131

{"aps":{"alert":{"title-loc-key":"push_fallback_title","loc-key":"push_fallback_body"},
        "mutable-content":1,"sound":"default"},
 "muu":{"v":1,"m":"<2731 caracteres>"}}
```

**Relay → FCM:**

```json
{ "message": { "token": "<token>", "data": { "v": "1", "m": "<2731 caracteres>" },
               "android": { "priority": "HIGH", "ttl": "172800s" } } }
```

**Registro en el relay** (app → relay):

```
POST /v1/registrations          {"platform":"apns","app":"com.example.muu","token":"00fc…","vapidKey":"BA1Hxz…"}
→ 202                           {"ts":1798000000}
(push silencioso al teléfono)   {"aps":{"content-available":1},"muu":{"v":1,"c":"k9Zt…"}}
POST /v1/registrations/confirm  {…los mismos datos…, "ts":1798000000, "challenge":"k9Zt…"}
→ 200                           {"endpoint":"https://relay.example.com/p/v1/k2.Qm9…","expiresAt":"2027-03-23T00:00:00Z","revokeToken":"…"}
```

## 17. Códigos de error

**JMAP** (`PushSubscription/set`):

| Situación | Error |
|---|---|
| Sesión sin alcance `push`, Basic o delegada | `forbidden` (de método) |
| Pedir `url` o `keys` en `/get` | `forbidden` (RFC 8620 §7.2.1) |
| `url` fuera de la allow-list, sin `https`, con puerto no permitido | `invalidProperties` · `["url"]` |
| `keys` ausente, punto fuera de la curva, `auth` de largo incorrecto | `invalidProperties` · `["keys"]` |
| Código de verificación incorrecto | `invalidProperties` · `["verificationCode"]` |
| Cuenta ajena, filtro o propiedad no soportados, urgencia inválida | `invalidProperties` · la ruta exacta (`emailPush/a7f3/filter`), como pide el borrador §5 |
| Intento de cambiar `url` o `keys` | `invalidProperties` |
| Tope de suscripciones | `overQuota` |
| Ritmo de creación | `rateLimit` |

`overQuota` ya existe como `SetError` (`internal/jmap/mail/submission.go:496`, `sieve.go:467`); `rateLimit` (RFC 8620 §5.3) sería nuevo. Los tipos de `SetError` son hoy cadenas dentro de `internal/jmap/mail`; `PushSubscription` no es un método de correo, así que el suyo vive junto al despachador de `internal/jmap`, con los mismos nombres.

**Relay:** tabla de §10.2. **Avisos:** `kind` de §6.5. Regla común (A-M8): los códigos no se renombran ni se reutilizan; lo desconocido se trata como desconocido.

## 18. Slices, criterios de aceptación y tests de mutación

Tallas: S (días), M (1-2 semanas). Revisión reforzada en todas: los tests de mutación de la tabla son obligatorios y se verifican neutralizando la línea sin romper la sintaxis, como en las épicas de seguridad anteriores.

### M2 — `muud`

| Slice | Talla | Criterios de aceptación | Test de mutación (debe fallar si…) |
|---|---|---|---|
| **P0** `internal/netguard` | S | Los tests actuales del proxy de imágenes pasan sin cambios; el push rechaza `http`, puertos fuera de la entrada, redirecciones, y cada rango de `forbiddenPrefixes`; `;private` solo aplica a su entrada. | …se quita el veto de la dirección marcada; …se permite una redirección. |
| **P1** `internal/webpush` | S | Vectores de RFC 8291 §5 y apéndice A, RFC 8188 §3.1 y RFC 8292 §2.4, byte a byte; todo cuerpo mide 2048; un JSON de 1946 bytes es un error, nunca un truncado; fuzz del descifrador de pruebas. | …se reutiliza la sal o la clave efímera; …se omite el delimitador `0x02`; …`exp` supera 24 h. |
| **P2** Esquema, `PushSubscription/get` y `/set`, capabilities, VAPID, verificación | M | Cada fila de §17; `url` y `keys` nunca salen en `/get`; ningún pedido a la URL antes de verificar, salvo el de verificación; 5 intentos fallidos destruyen; `pending` se borra a los 15 min; rotar VAPID cambia `sessionState` y la clave vieja firma hasta el plazo; `/get` solo devuelve las de la misma sesión. | …se envía a una suscripción `pending`; …la comparación del código no es de tiempo constante (se fija el uso de `subtle`); …se firma con la clave nueva una suscripción vieja; …falta el chequeo del alcance. |
| **P3** Candidatos y evaluación | M | Un test por fila de §7.2 (S-1…S-15), con ese nombre; el candidato nace en la transacción del mensaje (inyección de fallo entre insertar y promover); una cuenta sin suscripciones no escribe candidatos; sincronización inicial de 10.000 mensajes: **cero** candidatos. | …`PhaseBackfill` genera candidatos; …se evalúa antes del silencio; …se quita la segunda consulta de silencio (S-6) con el MOVE fallando; …se quita el filtro de rol (S-3). |
| **P4** Emisor | M | Cada fila de §8.3 con un servicio de push falso; 404 y 410 destruyen; 429 baja la frecuencia; el interruptor por origen se abre y se cierra; relay falso caído 2 h: al volver, un resumen por cuenta, cero duplicados, cero pérdidas; reinicio a mitad de envío: a lo sumo un duplicado con el mismo `id`; la URL no aparece en ningún log (test que captura la salida); p95 fila → POST ≤ 500 ms en el harness. | …un 410 no destruye; …se sigue una redirección; …se envía con la sesión cerrada (C-7); …la política `none` deja pasar `subject`. |
| **P5** Contador, foto vigente y `StateChange` | S-M | `EmailCount` solo si cambió; `updated` estrictamente creciente; leer en otro cliente saca el `id` de `muu:live`; tope de 40 con `muu:liveTruncated`; el consumidor interno no altera `Subscribers` (P-17). | …el consumidor del broker cuenta como SSE (una quinta pestaña debe seguir rechazada y la cuarta, aceptada, con push activo). |
| **P6** Avisos `MuuNotice` | S | Despertar un pospuesto avisa `mail.returned` una sola vez aunque el watcher gane la carrera (S-9); un envío fallido avisa `send.failed`; `session.revoked` sale antes de destruir y nunca demora la revocación más de 5 s. | …revocar espera al aviso sin tope; …el mensaje despertado también sale como `EmailPush`. |
| **P7** Operación | S | Métricas y auditoría de §15; `muuctl push status`, `vapid show`, `vapid rotate` y `test <cuenta>`; `deploy/README.md` con la sección de push (salida de red necesaria, allow-list, política, relay propio, UnifiedPush); `SECURITY.md` con las invariantes. | …destruir por sesión cerrada no audita. |

### M3 — `muu-relay`

| Slice | Talla | Criterios de aceptación | Test de mutación (debe fallar si…) |
|---|---|---|---|
| **R1** Núcleo | S-M | Sellar y abrir con rotación de `kid`; cada fila de §10.2; el orden de comprobaciones (un pedido inválido nunca llega a la plataforma); la ruta no aparece en logs; el test de arquitectura de imports. | …`k` no se compara con la clave sellada; …`aud` no se compara con el origen propio; …se acepta `exp` a 48 h; …cápsula vencida o revocada pasa. |
| **R2** APNs | M | Cabeceras y carga por clase contra un servidor HTTP/2 falso; renovación del token a los 50 min y nunca antes de 20; cada razón de error con su traducción; conmutación a la clave secundaria. | …`mutable-content` falta en la clase visible; …la clase silenciosa sale con prioridad 10; …`Unregistered` no devuelve 410. |
| **R3** FCM | S | Mensaje solo `data`; prioridad por clase; una sola `collapse_key`; traducción de errores; obtención y renovación del token de acceso con la biblioteca estándar. | …aparece un bloque `notification`; …`UNREGISTERED` no devuelve 410. |
| **R4** Registro y revocación | S-M | El desafío se verifica sin estado y vence a los 10 min; el desafío sale siempre silencioso; un endpoint revocado responde 404 en a lo sumo 60 s en todas las instancias; límites por IP y por token. | …confirmar no verifica el HMAC; …el desafío sale como aviso visible. |
| **R5** Operación | S | Métricas; imagen sin privilegios; compose de ejemplo; runbook (rotación de claves de APNs, FCM y sellado; qué hacer ante errores de credencial); `Sunset`; declaración de privacidad publicada. | — |

### Cierre

| Slice | Talla | Contenido |
|---|---|---|
| **G** Gate | S-M | §19 completo en dispositivos reales, con la app de M11 o un arnés mínimo; auditoría independiente de M2 y M3. |

**Total estimado:** M2 = L (3-4 semanas, como el plan). **M3 = M largo (2-3 semanas): por encima de la talla M del plan**, por el registro con prueba de posesión y la revocación, que el plan no contemplaba.

## 19. Qué hay que medir en dispositivos reales (P7)

| # | Medición | Por qué no alcanza el simulador |
|---|---|---|
| 1 | Latencia entrega SMTP → aviso visible, p50 y p95, iOS y Android, Wi-Fi y datos, pantalla apagada. | Es la meta del hito. |
| 2 | La extensión de iOS descifra 2048 bytes y prueba hasta 16 claves dentro de su tiempo y memoria. | Límites que el plan no pudo verificar (§8 del plan). |
| 3 | **El push silencioso del desafío llega con la app en primer plano**, en iOS, de forma fiable. | P-12 depende de esto; Apple no garantiza la entrega de pushes de fondo. |
| 4 | Qué muestra iOS cuando la extensión no puede descifrar o se queda sin tiempo. | Es el aviso de relleno; define el residuo de §4. |
| 5 | Descarte al leer en otro lado: tasa real en iOS con la app en segundo plano, suspendida y cerrada a la fuerza. | §7.4 lo declara de mejor esfuerzo; hay que saber cuánto. |
| 6 | Insignia: corrección tras un aviso visible y al abrir. | Idem. |
| 7 | Android: `HIGH` despierta en Doze; que la instalación no sea degradada tras 7 días de uso real. | FCM degrada por comportamiento observado. |
| 8 | Tras 3 días sin conexión: cuántos avisos llegan en cada plataforma y si `muu:seq` dispara la sincronización. | Depende de APNs y FCM. |
| 9 | Rotación del token de dispositivo: la app se registra de nuevo y recrea la suscripción sin perder avisos. | Solo ocurre en dispositivos. |
| 10 | UnifiedPush con un distribuidor real, sin Google. | Ruta sin relay. |
| 11 | Dos cuentas de dos servidores Muu distintos en un mismo teléfono. | Prueba de claves y A-M7. |

## 20. Decisiones que necesitan a los mantenedores

Cuatro. Lo demás está decidido en §3.

**D-P1 — ¿Las notificaciones vienen encendidas en una instalación nueva de Muu?**
Encendidas significa que el servidor de quien instala Muu queda autorizado a hablar con el relay del publicador. No manda nada hasta que un usuario instala la app y activa los avisos en su teléfono; a partir de ahí, el relay ve la dirección de ese servidor y los horarios de sus avisos, nunca el correo.
*Recomendación: encendidas, con un interruptor de una línea para apagarlas y un párrafo claro en la guía de instalación.* Si vienen apagadas, la mayoría de la gente instalará la app y no recibirá avisos sin entender por qué, que es exactamente lo que hoy pasa con Gmail y las cuentas IMAP.

**D-P2 — En iPhone, ¿el número rojo del ícono puede atrasarse a cambio de que nadie más lo vea?**
Para que ese número baje al instante cuando alguien lee un correo en la computadora, el relay y Apple tendrían que ver cuántos correos sin leer tiene cada persona. Si no lo ven, el número se corrige con el siguiente aviso o al abrir la app, y mientras tanto puede quedar viejo.
*Recomendación: que nadie lo vea.* Es la promesa del plan ("nadie en el medio ve el correo") y el atraso se corrige solo.

**D-P3 — ¿Qué promete el publicador sobre el relay gratuito?**
Dos cosas a la vez: un tope de uso razonable por servidor (para que una instalación enorme no degrade a las demás), y cuánto aviso previo se da si algún día el servicio se cierra o deja de ser gratuito.
*Recomendación: publicar un tope generoso, ampliable a pedido, y comprometer doce meses de aviso previo.* Quien necesite más o no quiera depender del publicador puede correr su propio relay con su propia app.

**D-P4 — ¿Se firma la declaración de privacidad del relay de §10.9?**
Compromete al publicador a no conservar las direcciones de los servidores que usan el relay ni los horarios de sus avisos. Es una promesa que nadie de afuera puede comprobar, así que vale lo que valga la palabra del publicador, y tiene consecuencias legales.
*Recomendación: firmarla, con revisión legal, y publicarla antes de la primera beta.*

## 21. Autoataque: lo que se encontró y lo que queda débil

**Corregido en este documento** (cada uno fue un defecto de un borrador anterior):

| Ataque | Corrección |
|---|---|
| El despachador de push, suscrito al broker, le quita una conexión SSE a cada cuenta. | P-17 y test de mutación en P5. |
| El silencio archiva con un MOVE que puede fallar; el aviso saldría igual. | S-6 consulta el silencio de nuevo, no se fía de la carpeta. |
| Despertar un pospuesto avisa dos veces (carrera entre el ejecutor y el watcher). | S-9. |
| El usuario quita la cuenta sin conexión y el teléfono recibe avisos de relleno para siempre. | Revocación en el relay y vencimiento del endpoint (§10.4). |
| El punto de registro del relay sirve para hacer aparecer avisos en un teléfono ajeno. | El desafío es silencioso (§10.3). |
| La cola guarda asuntos en reposo. | P-3. |
| Un `Topic` por hilo filtra estructura y rompe FCM. | P-8. |
| `sub` de VAPID entrega el contacto del operador. | P-13. |
| Un aviso podría ordenar el borrado del teléfono. | `session.revoked` es un indicio (§6.5). |
| El tamaño del cuerpo filtra el largo del asunto. | P-2. |
| Tras una caída del relay, todas las suscripciones reintentan a la vez. | Interruptor por origen y concurrencia creciente (§8.3). |
| Un JWT emitido para el relay se reutiliza contra otro servicio, o al revés. | `aud` exacto al origen propio (§10.2). |
| La cápsula, que es una credencial, queda en los logs de acceso. | Prohibido registrar la ruta, con test (§9.2, §10.7). |
| Revocar la sesión y enviar a la vez. | El emisor consulta la sesión en cada envío (C-7). |
| El operador cambia la política y los avisos ya encolados salen con contenido. | La política se aplica al enviar (§6.8). |

**Lo que queda débil, sin maquillaje:**

1. **La privacidad frente al relay es de confianza.** El relay ve la IP del operador (y por DNS inverso su host), cuántos dispositivos tiene y cuándo recibe correo cada uno. Ningún mecanismo lo impide; solo D-P4, un relay propio o UnifiedPush.
2. **iOS: descarte e insignia son de mejor esfuerzo**, y no hay forma de ocultar un aviso que no se pudo descifrar. Depende de mediciones (§19, 4-6).
3. **Aviso de relleno como molestia.** Quien tenga un endpoint y la clave privada VAPID que lo autoriza (un operador malicioso, o un ladrón de la base y de la clave maestra de un Muu) puede hacer aparecer "Correo nuevo" en ese teléfono hasta que venza o se revoque.
4. **Un solo proveedor para la app oficial.** Las claves de APNs y FCM son del publicador; si el relay cae, no hay avisos para nadie en iOS.
5. **Los límites del relay son por instancia** y aproximados; un operador registrado puede consumir hasta su tope.
6. **El registro depende de que iOS entregue un push de fondo a una app en primer plano** (§19, 3). Si no es fiable, P-12 hay que rehacerlo, y la alternativa visible reabre el ataque que evita.
7. **El borrador -06 puede cambiar.** La capability propia protege a las apps instaladas, pero migrar al RFC tendrá costo.
8. **La API de FCM se está moviendo** (§23): el campo `token` figura como obsoleto en favor de `fid`, y existe `android_v2`.
9. **Los umbrales de "atrasado" (10 min, 24 h, 20 mensajes) son criterio**, no medición. La regla del correo a uno mismo no tiene fuente en Gmail.
10. **La insignia cuenta un solo buzón por cuenta.**
11. **`muud` es de una sola instancia** (el broker es en memoria). La cola usa `SKIP LOCKED` y no estorbaría a dos instancias, pero no se diseña para eso.
12. **Sin atestación**, un cliente modificado en un teléfono puede registrarse en el relay. Solo consigue avisos para ese mismo teléfono.

## 22. Contradicciones entre documentos y código

Vale el código. Ninguna se corrige aquí.

| Documento | Dice | El código hace |
|---|---|---|
| `L2-sync-engine.md` §2.5 | "Cuentas sin sesión activa: watcher se apaga tras N min." | No existe: hay un watcher por cuenta siempre. **El push depende de eso**; si algún día se implementa el apagado, rompe los avisos. Queda como invariante. |
| `L2-sync-engine.md` §2.5 | Reconciler "default 6 h". | 15 minutos, y el propio código explica por qué (`internal/sync/watcher.go:107-135`). |
| `L2-jmap-write.md` W-A4 | "heartbeat (comentario SSE) cada 30 s". | Un evento `ping` con datos, con intervalo pedido por el cliente (30-300 s) y desactivable con `ping=0` (`eventsource.go:557-600`). Es lo que pide RFC 8620 §7.3. |
| `L2-jmap-write.md` W-A4 | "`Last-Event-ID` para resume". | El id es la foto del estado; no hay historial que reanudar (`eventsource.go:36-58`). Correcto, pero no es un "resume". |
| `internal/sync/pipeline.go:85-90` (comentario) | "InsertMessages has no ON CONFLICT clause." | Sí la tiene (`internal/store/messages.go:38-50`). El comentario quedó viejo. |
| `L3-mobile-app-plan.md` M3 | El relay "guarda solo `id opaco → token…`". | Esta spec no guarda nada (P-1). Es más estricto; se anota para que el plan no se lea como contrato. |
| `L3-mobile-app-plan.md` M2 | "tope por cuenta". | Tope por cuenta **y por sesión** (§9.3): con A-M7 el tope por cuenta solo no acota un ingreso. |
| `L3-mobile-app-plan.md` M3 | Talla M. | M largo (§18). |
| `L3-mobile-app-plan.md` M2 | "`EmailPush`/`EmailCount`" del borrador para todo aviso. | El borrador excluye expresamente lo creado por APPEND: un pospuesto que vuelve no es un `EmailPush`. Por eso existe `MuuNotice`. |
| Canon 08, síntesis 17 | "the badge counts unread mail in notified folders". | Un buzón por cuenta (§6.4). |

## 23. No verificado (no funda decisiones)

- Que APNs conserve un solo aviso por app mientras el dispositivo está sin conexión: sale de la guía archivada de Apple, que hoy no se pudo recuperar.
- Los límites de memoria y tiempo de la extensión de notificaciones más allá de "about 30 seconds" (Apple no publica el de memoria).
- Que un push de fondo llegue de forma fiable a una app en primer plano (§19, 3).
- El alcance real de la obsolescencia de `token` frente a `fid` y de `android_v2` en FCM: vistos en la referencia el 2026-12-23, sin leer la guía de migración.
- Cómo cuenta FCM los 4096 bytes de `data` (claves más valores); se dejó margen.
- Los hosts de los servicios Web Push de Chrome, Firefox y Edge para el preset `@webpush`. Solo se verificó el de Apple (`*.push.apple.com`).
- Si algún servicio Web Push exige `sub` en el JWT.
- Qué hace Gmail con el aviso de un correo que uno se manda a sí mismo, y qué cuenta la insignia de iOS (ya UNSOURCED en el canon 08).
- El comportamiento del token de dispositivo y de las claves de APNs tras traspasar una app a otro equipo.
- La fecha y el estado de mantenimiento de UnifiedPush SERV_1.2.0 (se leyó la especificación, no su historial).
- Los números de capacidad de §10.7: son cuentas, no mediciones.

## 24. Fuentes (recuperadas el 2026-12-23)

- RFC 8620 §7.1, §7.2, §8.6-8.8 — `rfc-editor.org/rfc/rfc8620`
- RFC 8030 §5, §7.2, §7.3, §8 — `rfc-editor.org/rfc/rfc8030`
- RFC 8291 §2-4, §7, apéndice A; RFC 8188 — `rfc-editor.org/rfc/rfc8291`
- RFC 8292 §2-5 — `rfc-editor.org/rfc/rfc8292`
- RFC 9749 (marzo de 2025) §3-6 — `rfc-editor.org/rfc/rfc9749`
- `draft-ietf-jmap-emailpush-06` (2026-12-08; documento del grupo de trabajo JMAP; vence el 2027-06-11) — `datatracker.ietf.org/doc/draft-ietf-jmap-emailpush/`
- Go: notas de la versión 1.24 (`crypto/hkdf`) y 1.27 — `go.dev/doc/go1.24`, `go.dev/doc/go1.27`
- Apple: *Sending notification requests to APNs*, *Handling notification responses from APNs*, *Establishing a token-based connection to APNs*, *Generating a remote notification*, *Modifying content in newly delivered notifications*, *Pushing background updates to your app*, *Sending web push notifications in web apps and browsers*, y la referencia del permiso `com.apple.developer.usernotifications.filtering` — `developer.apple.com/documentation/usernotifications`
- Firebase: referencia REST v1 (`projects.messages`, `messages:send`, `ErrorCode`), *Set and manage Android message priority*, *Throttling and quotas*, *Scale FCM*, *Understanding message delivery* — `firebase.google.com/docs`
- UnifiedPush: especificación de servidor SERV_1.2.0 y de Android AND_3.1.0 — `unifiedpush.org/developers/spec/`

## 25. Aprobación

- [ ] Auditoría independiente de esta especificación (seguridad y protocolo).
- [ ] D-P1…D-P4 respondidas por los mantenedores.
- [ ] Contrato de §12 conciliado con `L2-device-sessions.md` (en especial C-3, C-6 y C-9) y número de migración confirmado.
- [ ] Mediciones 2, 3 y 4 de §19 hechas con un arnés mínimo **antes** de codificar R4: si la 3 falla, P-12 se rediseña.
