# Spec L2 — Push desde el servidor (M2) y relay de notificaciones (M3)

> **Estado:** v2.1, **aprobada para construir** (2026-12-23), tras una auditoría independiente en dos pasadas cuyas correcciones están incorporadas (registro de cambios al final).
> **Fecha:** 2026-12-23 · **Nivel:** L2 · **Autor:** mantenedores de Muu
> **Base:** `L3-mobile-app-plan.md` §2 (P2, P4, P7), §3 (A-M5, A-M7…A-M10), §4 (M2, M3, M11), §7, §8 · ADR-001 §2, §4, §5 · `L2-device-sessions.md` §5.11, §6.3, §7 · `L2-jmap-write.md` (W-A4) · `L2-sync-engine.md` §2.5 · canon `research/08` §12
> **Hito de cierre:** un correo entregado por SMTP a una casilla de prueba aparece como notificación con remitente y asunto en un iPhone y en un Android reales, con la app cerrada, sin que el relay, Apple ni Google puedan leer nada; apagar el relay dos horas no pierde ni duplica avisos.
> **Convención:** todo estándar o hecho de plataforma citado aquí se verificó contra la fuente viva el 2026-12-23 (§24). Lo que no se pudo verificar está en §23 y no funda ninguna decisión. Los nombres de host son de ejemplo (`mail.example.com` = el Muu de un operador, `relay.example.com` = el relay del publicador).

---

## 1. Objetivo y no-alcance

**Objetivo.** Llevar al teléfono, con la app cerrada, lo que el watcher ya sabe en ~500 ms: que llegó correo. Dos piezas:

- **M2, en `muud`:** `PushSubscription` (RFC 8620 §7.2), VAPID (RFC 8292, anunciado según RFC 9749), cifrado de punta a punta (RFC 8291), el objeto de aviso de correo (`draft-ietf-jmap-emailpush-06`, tras una capability propia), una cola durable y las reglas de qué avisa y qué no.
- **M3, binario `muu-relay`:** recibe Web Push estándar del Muu de cualquier operador y lo reenvía a APNs o FCM, sin poder leerlo y sin base de datos de dispositivos.

**No-alcance.** La extensión de notificaciones de iOS, el servicio de Android, canales, acciones y agrupación (M11; hereda §6.9). Las sesiones de dispositivo (M1; solo el contrato de §12). La interfaz de Web Push de la PWA (§11).

**Fuera de la primera versión, con nombre** (cada uno dice en su sección cómo se agrega después sin romper una app instalada): prueba de posesión en el registro del relay (§10.3); `StateChange` por push (§5.2); período de transición al rotar la clave VAPID (§5.4); el preset `@webpush` (§11); la lista de revocación del relay en PostgreSQL para varias instancias (§10.4); el resumen de suscripciones para "Tus dispositivos" (§12, C-8); que la extensión de iOS lea el correo de su Muu (§12, C-9); la vista previa del texto del correo en el aviso (§6.8).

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
| **Todo UID nuevo en una carpeta** entra como `PhaseIncremental`: también un correo viejo que otro cliente mueve o copia a Recibidos. | `internal/sync/incremental.go:419-435` |
| La reconexión, el overflow y el reconciler usan **la misma pasada incremental** (`sweepAll`): el correo que llegó con `muud` caído entra como `PhaseIncremental`, igual que el correo en vivo. | `internal/sync/watcher.go:490`, `:635`, `:836`, `reconciler.go:333` |
| El commit de un lote es: insertar → referencias de blobs → hilos → **silenciar**. `InsertMessages` **abre su propia transacción** e informa qué filas creó de verdad (id 0 = ya existía). | `internal/sync/pipeline.go:421-482`, `internal/store/messages.go:52-58` |
| Cada mensaje guarda el hash de su contenido crudo, con índice por cuenta. | `internal/store/migrations/0002_core_schema.sql:198`, `:323` |
| Silenciar archiva por IMAP MOVE **después** de insertar en Recibidos, no devuelve nada y, si la cuenta no tiene carpeta de archivo o el MOVE falla, la respuesta **se queda en Recibidos**. | `internal/sync/mute.go:223`, `:119` |
| Despertar un pospuesto es un **APPEND de los mismos bytes con fecha interna nueva** y las banderas conservadas; la fila se refleja en el store por el ejecutor, en carrera con la pasada del watcher. | `internal/sync/snooze.go:282`, `:314`, `internal/sync/append.go:172`, `:184` |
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
| **P-1** | **El relay no guarda dispositivos.** El endpoint que la app recibe es una cápsula sellada (AES-256-GCM) con el token del dispositivo, la plataforma y la clave VAPID autorizada. El relay la abre en cada pedido. Único estado: una lista de revocación de ids aleatorios. | No hay base que robar y no hay purga que pueda fallar. **Es más estricto que el plan L3**, que aceptaba una tabla `id → token, plataforma, clave`. | La tabla del plan. |
| **P-2** | **Todo cuerpo de push mide exactamente 2048 bytes.** | El tamaño deja de filtrar el largo del asunto, y no distingue un aviso de correo de una verificación. Entra con margen en APNs, FCM y Web Push (§6.2). | Relleno por tramos; tamaño libre. |
| **P-3** | **La cola guarda hechos, no textos.** Guarda "mensaje 812 para la suscripción 7"; el asunto se lee del store al enviar. | No hay una segunda copia del contenido en reposo; el estado y la política se evalúan en el último momento; juntar varios avisos es gratis. | Guardar el aviso ya armado. |
| **P-4** | **Los avisos de correo siguen el modelo de `draft-ietf-jmap-emailpush-06`**, anunciado bajo la capability propia `https://github.com/GrupoNU/muu/ns/push` con el número de borrador **fijo en 6**. Donde Muu se aparta, lo dice (§6.6). | El borrador está activo (versión -06 del 2026-12-08) y tuvo tres revisiones en seis semanas: una app instalada no se corrige desde el servidor. Cuando sea RFC se anuncia además el URN estándar. | Usar ya `urn:ietf:params:jmap:emailpush`; inventar un formato propio. |
| **P-5** | **Solo una sesión de dispositivo con el alcance de push puede suscribirse** (más adelante, también una de navegador). Basic y las sesiones delegadas reciben `forbidden`, en `/get` y en `/set`. | RFC 8620 §7.2 exige destruir la suscripción cuando la credencial se revoca. Con Basic no hay nada que revocar salvo la contraseña. | Aceptar Basic con vencimiento a 7 días. |
| **P-6** | **`keys` es obligatorio.** | P4 del plan. RFC 8620 lo deja opcional, pero §8.7 lo exige cuando hay un tercero en el medio, que es siempre nuestro caso. | Avisos en claro "sin contenido". |
| **P-7** | **Lo único que el relay sabe del aviso es su clase**: visible (`Urgency: high` o `normal`) o silencioso (`low` o `very-low`). El tipo va cifrado (A-M9). | Apple y Google exigen declarar si el aviso se muestra. Esa distinción ya la ve el sistema operativo. | Todo visible y filtrar en el teléfono (requiere un permiso especial de Apple); el tipo en claro. |
| **P-8** | **El aviso de correo no lleva `Topic`.** Solo lo lleva la clase silenciosa, con un valor constante por suscripción. | Un `Topic` por conversación permitiría agrupar mensajes del mismo hilo; y FCM admite solo 4 claves de colapso por dispositivo. | `Topic` por hilo. |
| **P-9** | **El descarte en el teléfono viaja como una foto, no como un evento**: la lista de avisos que siguen vigentes y el contador. | Una foto se puede pisar con otra más nueva y sobrevive a pérdidas. | Un mensaje de descarte por correo leído. |
| **P-10** | **El contador de la insignia viaja cifrado.** El relay nunca ve un número. | P4. Costo asumido: en iOS la insignia puede atrasarse (§7.4). Es D-P2. | `aps.badge` en claro. |
| **P-11** | **El relay no encola.** Responde cuando APNs o FCM respondieron. La cola durable es la de `muud`. | Un solo dueño de los reintentos; el relay puede reiniciarse sin perder nada. | Cola en el relay. |
| **P-12** | **Registro directo en el relay, sin prueba de posesión en la primera versión** (§10.3). | La prueba defendía de un solo caso (alguien que ya tiene el token de dispositivo de otra persona, que no es público y `muud` nunca ve) y a cambio hacía depender **todo el alta de avisos en iOS** de que un push de fondo llegue a una app en primer plano, que Apple no garantiza. Era el punto más frágil de la v1. | La prueba de posesión de la v1 (queda diseñada como `/v2`); atestación obligatoria (rompe los builds comunitarios). |
| **P-13** | **El VAPID de Muu no incluye `sub`.** | RFC 8292 §2.1 lo deja opcional ("MAY include"), y es un contacto: mandaría el correo del operador a cada servicio de push. El relay no lo pide. | `sub` obligatorio. |
| **P-14** | **Copia propia:** se omite el aviso solo si el Message-ID coincide con un envío hecho por Muu desde esa cuenta **en los últimos 10 minutos y** el remitente es una identidad de la cuenta. | El Message-ID solo lo elige quien manda: sin las otras dos condiciones, cualquiera que conozca un Message-ID de la víctima haría llegar su correo sin aviso. | Solo Message-ID (v1); omitir todo correo con remitente propio. |
| **P-15** | **Correo atrasado** (más de 10 min entre la entrega y el aviso): un solo aviso resumido por cuenta; pasado un día, ninguno. | Tras una caída de `muud` o del relay nadie quiere cuarenta avisos; tampoco silencio. | Avisar cada uno; no avisar ninguno. |
| **P-16** | **El validador anti-SSRF se extrae a `internal/netguard`** y lo usan el proxy de imágenes y el push, cada uno con su política. | Hoy es privado de `jmaphttp` y permite `http` y redirecciones. | Copiarlo. |
| **P-17** | **Un consumidor interno del broker no cuenta como conexión SSE.** | Hoy contaría (§2) y cada cuenta con push perdería una de sus 4 conexiones de navegador. | Suscribirse con `StateEvents` tal cual. |
| **P-18** | **Solo avisa la primera aparición de un contenido en la cuenta.** Hay candidato solo si ningún otro mensaje de la cuenta con el mismo hash de contenido crudo (contando los ya borrados) existía desde más de 2 minutos antes; las copias simultáneas de una misma entrega son todas candidatas (§7.1). | Mover o copiar un correo viejo a Recibidos crea un UID nuevo y hoy sería un "correo nuevo" (§2). Una sola regla cubre mover, copiar, `fileinto :copy` y el pospuesto que despierta, y coincide con el borrador, que excluye lo que no es una entrega. | Deduplicar por Message-ID (lo elige el remitente). |
| **P-19** | **El aviso nunca lleva texto del cuerpo.** Remitente y asunto, o nada. `preview` no se ofrece. | Decisión de los mantenedores del 2026-12-23 (§6.8). No se manda lo que nunca se va a mostrar. | `preview` en el aviso, oculto por la app. |
| **P-20** | **Un 429 frena a una suscripción, no al servicio entero**, salvo que el relay diga que el tope es de la clave. | Con el tope por origen, un usuario con una lista ruidosa (o un atacante que se manda correo) demoraba los avisos de toda la instalación. | Bajar la frecuencia hacia el origen ante cualquier 429 (v1). |
| **P-21** | **El candidato se inserta en la transacción del mensaje, dentro de un savepoint.** | Si las tablas de push están sanas, el aviso no se pierde aunque el proceso muera; si están rotas, el savepoint se deshace y el correo se guarda igual. El sync nunca depende del push. | Misma transacción sin savepoint (un error de push abortaría el lote de correo); escritura aparte (ventana de pérdida). |

## 4. Modelo de amenazas

Qué puede saber o hacer cada actor. "Contenido" es remitente, asunto, carpeta, cuenta y tipo de aviso.

| Actor | Ve / puede | No ve / no puede |
|---|---|---|
| **Relay** (publicador) | La **IP de origen del servidor del operador**, y con ella, por DNS inverso, casi siempre su nombre de host: un servidor de correo publica su PTR. La clave pública VAPID de esa instalación (un seudónimo estable). Para cada aviso: a qué token va, la plataforma, la hora, la clase y el TTL. Con eso puede estimar cuántos dispositivos tiene cada servidor y a qué horas recibe correo cada uno. Puede descartar, demorar o **repetir** avisos, y mandar un aviso de relleno ("Correo nuevo") a cualquier dispositivo del que haya visto el endpoint. | El contenido (cifrado con claves que solo tienen el Muu y el teléfono). La dirección, la cuenta, la carpeta. Ni fabricar un aviso con contenido válido. |
| **Apple / Google** | El token, la app, la IP del relay (no la del operador), la hora, el tamaño (constante), la clase. El identificador de colapso de la clase silenciosa (constante). Pueden repetir o descartar. | El contenido, qué servidor Muu originó el aviso, cuántas cuentas tiene el dispositivo (§6.1). |
| **Observador de red** entre el operador y el relay | Que esa IP habla con el relay, cuándo y cuánto. | Todo lo demás. |
| **Observador de red** junto al teléfono | Actividad en la conexión permanente con APNs o FCM. | A qué app o cuenta corresponde. |
| **Operador malicioso** | Todo el correo (es su servidor). El endpoint y las claves públicas del dispositivo. Puede mandar avisos falsos pero válidos a sus propios usuarios, y seguir avisando a un dispositivo que quitó la cuenta hasta que el endpoint venza o se revoque (§10.4). | Los tokens de APNs o FCM (van sellados). Avisar a dispositivos que no se registraron con su clave. Hacerse pasar por **otro** servidor en el mismo teléfono, **si la app cumple §6.9** (un par de claves por suscripción). |
| **Cliente malicioso** que registra un endpoint hostil | Hacer que Muu mande **un** POST cifrado a una URL de un host de la allow-list, y más solo si demuestra que la recibe. El cuerpo no lo controla. | Apuntar fuera de la allow-list, a direcciones privadas o a otros puertos (§9). Recibir avisos de cuentas a las que su sesión no accede. Superar los topes. |
| **Quien conoce el token de dispositivo de otra persona** | Registrarlo en el relay con una clave propia y mostrar en ese teléfono avisos de relleno, hasta 60 por hora (§10.3, residuo declarado). | Leer nada; el token no es público y `muud` nunca lo ve. |
| **Quien conoce un Message-ID de la víctima** | Nada (P-14, P-18). | Suprimir un aviso. |
| **Ladrón del estado del relay** | No hay base de dispositivos. Con la clave de sellado **y** endpoints (que solo guardan los Muu, cifrados): tokens. Con además la clave de APNs o FCM: avisos de relleno. | Correo, direcciones, hosts, contenido de avisos. |
| **Ladrón de la base de un Muu** | Lo que ya implica esa base (el correo). Las suscripciones están selladas con la clave maestra. | Tokens de dispositivo. |

Residuos que se aceptan y se declaran (§21): la privacidad frente al relay es de **metadatos y de confianza**; iOS no deja a la app ocultar un aviso que no supo descifrar; parte del modelo depende de obligaciones de la app (§6.9).

## 5. Protocolo JMAP

### 5.1 Capabilities

| Capability | Valor de sesión | Notas |
|---|---|---|
| `urn:ietf:params:jmap:webpush-vapid` (RFC 9749 §3) | `{ "applicationServerKey": "<P-256 sin comprimir, base64url>" }` | Estándar. |
| `https://github.com/GrupoNU/muu/ns/push` | `{ "emailpushDraft": 6, "bodyBytes": 2048, "contentPolicy": "summary" \| "none", "noticeKinds": ["mail.returned","send.failed","session.revoked","device.added"], "stateChange": false, "pushHosts": ["relay.example.com", …], "maxSubscriptions": 2 }` | `pushHosts` es la allow-list (solo hosts). |
| La misma, por cuenta | `{ "filterConditions": ["inMailbox","inMailboxOtherThan"], "maxFilterDepth": 1, "countProperties": null, "emailProperties": ["id","threadId","mailboxIds","receivedAt","from","subject","keywords","hasAttachment"] }` | Nombres y semántica del borrador -06 §2.1. **Sin `preview`** (P-19). |

**Quién las ve.** Ambas se anuncian solo si el push está activo **y la sesión puede suscribirse**: es una sesión de dispositivo con el alcance `https://github.com/GrupoNU/muu/ns/scope/push`. Esto se aparta del perfil OAuth de correo (§10.3.1), que entrega `webpush-vapid` con el alcance `mail`; es deliberado (A-M10).

**Método → alcance.** M1 controla los alcances por capability, y `PushSubscription/*` pertenece a `urn:ietf:params:jmap:core`, que va con `mail`. Por eso `L2-device-sessions.md` §5.11 lleva además una tabla método → alcance que **gana** sobre la de capabilities. Sus entradas de M2:

| Método | Alcance exigido | Sin él |
|---|---|---|
| `PushSubscription/get` | `…/ns/scope/push` | error de método `forbidden` |
| `PushSubscription/set` | `…/ns/scope/push` | error de método `forbidden` |

No hay rutas HTTP nuevas en `muud`.

### 5.2 El objeto `PushSubscription`

| Propiedad | Regla |
|---|---|
| `id` | Opaco, del servidor. |
| `deviceClientId` | Obligatorio, 1-255 bytes. No es el id de dispositivo de M1 y no se confía en él; único por sesión. |
| `url` | `https://`, host en la allow-list, sin usuario, sin fragmento, ≤ 2048 bytes. Inmutable. Nunca se devuelve. |
| `keys` | **Obligatorio** (P-6): `p256dh` (65 bytes, punto validado sobre la curva) y `auth` (16 bytes). Inmutable. Nunca se devuelve. |
| `verificationCode` | Nulo al crear; el cliente lo fija con el valor recibido por push. |
| `expires` | **El del cliente, o `null`.** El servidor no lo fija ni lo acota: RFC 8620 §7.2, para credenciales con vida propia, dice "SHOULD NOT set or bound the expiry time" y "MUST expire it when the session expires". La suscripción muere por el gancho de M1 (§12). |
| `types` | **Debe ser `[]`.** `null` o una lista con tipos se rechaza con `invalidProperties` (ver abajo). |
| `emailPush` | Mapa `accountId → { filter, properties, urgency }` (borrador §5). `urgency`: `normal` o `high`. |
| `emailCount` | Mapa `accountId → { mailboxId, property, urgency }`. `urgency`: `very-low` o `low`. |
| `muuNotices` | Propio. Mapa `accountId → { kinds: String[] \| null }`; `null` = todos los de `noticeKinds`. |
| `muu:state` | Propio, solo lectura: `pending`, `active`, `suspended` o `closing`. Le dice a la app cuándo recrear (§8.3). |

- Las claves de los tres mapas deben ser cuentas de `Info.Accounts()` de **esa sesión** (A-M7). Se validan al crear **y se vuelven a comprobar al enviar**: si la sesión ya no accede a una cuenta, se la quita del mapa en ese momento (borrador §5). No hace falta ningún evento de M1.
- `PushSubscription/get` devuelve solo las suscripciones de la misma sesión.
- **`StateChange` por push, fuera de la primera versión.** Se aparta de RFC 8620 §7.2 (donde `types: null` significa "todos"): un cliente de terceros que lo quiera recibe un error que nombra `types`. La capability anuncia `"stateChange": false`. *Agregarlo después:* el servidor pasa a aceptar otros valores y anuncia `true`; la app instalada, que manda `[]`, no cambia.

### 5.3 Verificación

1. `PushSubscription/set` crea la fila en estado `pending` y responde de inmediato.
2. El servidor manda **un** `PushVerification` cifrado a `url` (`Urgency: high`, `TTL: 300`), con `verificationCode` de 256 bits aleatorios. En la base se guarda solo su SHA-256.
3. Hasta que el cliente fije el código correcto no sale ningún otro pedido hacia esa URL (RFC 8620 §7.2.2, MUST).
4. Código incorrecto → `invalidProperties`. Al quinto intento fallido la suscripción se destruye.
5. Una suscripción `pending` se borra a los 15 minutos.
6. Reintentos del envío de verificación: hasta 2, solo ante error de red o 5xx, dentro de 30 s. Nunca ante un 4xx. RFC 9749 §6 lo prohíbe expresamente para el 403; aquí la regla es más estricta a propósito.
7. `PushVerification` es de clase visible: en iOS llega como alerta. Por eso la app crea y renueva suscripciones **solo en primer plano** (§6.9), donde puede no presentarla.

### 5.4 VAPID

- Un par P-256 por instalación, generado en el primer arranque con push activo. La clave privada se sella con el keyring existente (`internal/crypto`); `muuctl key rotate` la reescribe.
- Cada POST lleva `Authorization: vapid t=<JWT ES256>, k=<clave pública>` (RFC 8292 §3). `aud` = el origen de la URL; `exp` = ahora + 12 h; sin `sub` (P-13); sin `iat` ni `nbf`. El JWT se reutiliza por origen hasta una hora antes de vencer (RFC 8292 §5 lo recomienda).
- **Tolerancia de reloj.** El reloj del operador puede **adelantar** casi 12 h. Si **atrasa más de 1 h**, el JWT reutilizado llega vencido al relay en el tramo final de cada ciclo: el relay responde 403, `muud` firma uno nuevo y reintenta (§8.3). Si el atraso supera las 12 h, todo JWT nace vencido: es una falla del origen, con alerta.
- La suscripción recuerda con qué clave se creó y se firma siempre con esa (RFC 9749 §4, MUST).
- **Rotación = destrucción.** `muuctl push vapid rotate` genera la clave nueva, cambia `sessionState` y **destruye todas las suscripciones** (RFC 9749 §5 lo permite: "or immediately"). La app, que debe vigilar la sesión (RFC 9749 §5, MUST del cliente), se registra de nuevo en el relay con la clave nueva y recrea su suscripción la próxima vez que se abre. Hasta entonces ese teléfono no recibe avisos: el comando lo dice y pide confirmación. *Agregar después el período de transición:* es solo del servidor (seguir firmando lo viejo con la clave vieja un tiempo); la app no cambia.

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

El cuerpo HTTP es exactamente el mensaje `aes128gcm` de RFC 8291: cabecera de 86 bytes, texto cifrado y etiqueta de 16. El texto en claro es **un** objeto JSON en UTF-8 con `@type`. Nada más viaja: ni identificador de suscripción ni de cuenta en claro. El teléfono, que puede tener varias suscripciones (una por ingreso), prueba sus claves hasta que una descifra (máximo 16); así ni el relay ni la plataforma aprenden cuántos ingresos hay detrás de un aviso. **La clave que descifra identifica al servidor de origen**; por eso §6.9 exige un par distinto por suscripción.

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
      "keywords": {}, "hasAttachment": true }
  ],
  "muu:seq": 418,
  "muu:omitted": 0
}
```

- `emails` lleva solo las propiedades pedidas, en el orden pedido. Recortes del servidor, siempre en frontera de carácter: `from` solo el primer remitente, nombre ≤ 80 bytes; `subject` ≤ 240 bytes. Lo recortado se nombra en `"muu:truncated": ["subject"]` dentro del correo.
- **Varios correos en un aviso** (el borrador lo permite): del más nuevo al más viejo, tantos como entren enteros. Si sobran, hasta dos avisos más en el mismo ciclo; el resto se cuenta en `muu:omitted`.
- `muu:seq` crece de a uno por suscripción en cada aviso visible. Sirve para dos cosas, ambas obligaciones de la app (§6.9): descartar una repetición y detectar un hueco. No es un secreto ni una garantía de entrega.
- `EmailCount` suelto es la foto de P-9:

```json
{ "@type": "EmailCount", "accountId": "a7f3", "count": 1,
  "updated": "2026-12-23T14:09:40.120Z",
  "muu:live": ["M9c21"], "muu:liveTruncated": false }
```

  `muu:live` son los correos de esa cuenta ya avisados a esta suscripción que siguen sin leer y en su carpeta (tope 40). El teléfono quita todo aviso de esa cuenta que no esté en la lista; si `muu:liveTruncated` es verdadero, no quita nada y sincroniza. El cliente ignora un `EmailCount` cuyo `updated` no sea posterior al último procesado (borrador §4).
- El contador es de **un** buzón por cuenta (`EmailCountConfig.mailboxId`, como el borrador). Con una sola carpeta avisada, Recibidos, que es el caso por defecto, coincide con lo que pide el canon 08. Limitación declarada en §21.

### 6.5 `MuuNotice` y códigos estables (A-M8)

```json
{ "@type": "MuuNotice", "accountId": "a7f3", "kind": "mail.returned",
  "emails": [ { "id": "Mb7e0", "threadId": "T4410", "subject": "Presupuesto revisado" } ],
  "muu:seq": 419 }
```

| `kind` | Significado | Datos | Quién lo origina |
|---|---|---|---|
| `mail.returned` | Un correo pospuesto volvió a Recibidos. | `emails` (mismas propiedades que `emailPush`) | `wakeMessage` |
| `send.failed` | Un envío falló de forma definitiva. | `submissionId`; el detalle por destinatario se lee de `EmailSubmission/get`, también como códigos | `failPermanently` |
| `session.revoked` | Esta sesión fue cerrada desde otro lado. | ninguno, **ni siquiera `accountId`**: la cuenta puede no existir ya, y al ingreso lo identifica la clave que descifra | el gancho de M1 (§12, C-6) |
| `device.added` | Se inició sesión en un dispositivo nuevo. Va a las **otras** sesiones de dispositivo de la cuenta. | `deviceId` (el id público de M1) | M1, al crear una sesión (§12, C-10) |

Reglas:
- Un `kind` desconocido se muestra como genérico, nunca como éxito ni como error.
- `session.revoked` es **un indicio, no una orden**: la app contacta al servidor y borra los datos solo si el servidor responde con la señal de borrado de M1. Un aviso nunca autoriza por sí mismo una acción destructiva.
- `device.added` existe porque el correo de "nuevo dispositivo" lo puede borrar la misma sesión que anuncia, antes de que nadie lo vea. No pasa por las reglas de §7.2 que miran un mensaje; sí por S-13, S-14 y S-15.

### 6.6 Dónde nos apartamos del borrador -06

`emailpushDraft: 6` promete el **modelo de objetos** del borrador, no su semántica completa. Diferencias, todas bajo la capability propia:

| El borrador dice | Muu hace | Por qué |
|---|---|---|
| Si un correo no entra, "MUST omit that property and all subsequent properties". | Recorta `subject` y el nombre del remitente y lo marca en `muu:truncated`. | Un asunto recortado sirve más que ninguno. Con el tamaño fijo, además, casi nunca ocurre. |
| Si no entran todos, "MUST split them across multiple EmailPush objects", sin tope. | Hasta 3 avisos por ciclo; el resto en `muu:omitted`. | Es la defensa contra tormentas (§7). |
| El filtro se evalúa una vez, tras la entrega. | Se evalúa al enviar, y además se suprime por leído, rol del buzón, silencio y antigüedad (§7.2). | P-3, y la vara de Gmail. |
| `properties` admite todo lo de `Email/get` salvo `bodyValues`. | Solo `emailProperties`; `preview` no existe. | P-19. |
| `EmailPush` y `EmailCount` se mandan "regardless of the types property". | Igual, y además `types` debe ser `[]`. | §5.2. |
| Solo entregas; lo creado por APPEND no cuenta. | Igual (P-18). El pospuesto que vuelve es `MuuNotice`. | — |

### 6.7 Ingreso ≠ cuenta (A-M7) e idioma

- Una suscripción pertenece a un ingreso y puede cubrir varias cuentas; por eso todo objeto lleva `accountId` (salvo el aviso `session.revoked`, §6.5) y los tres mapas se indexan por cuenta. El teléfono identifica un aviso por (suscripción que lo descifró, `accountId`).
- El servidor **no manda texto de interfaz**: manda datos y códigos; el título y las frases los pone la app en el idioma del dispositivo. Tampoco manda el nombre de la carpeta: manda su id, y la app la nombra (la de rol `inbox` se llama **Recibidos**). El aviso de relleno usa `title-loc-key` y `loc-key` de APNs y recursos en Android.

### 6.8 Qué se muestra y política del operador

**Decisión de los mantenedores (2026-12-23), que esta spec cumple:** con el teléfono bloqueado el aviso muestra **remitente y asunto**; **nunca texto del mensaje**, tampoco al mantener apretado; con el contenido oculto, **solo la cantidad de correos nuevos**. La carpeta se llama **Recibidos**.

| Situación | Qué muestra el teléfono | De dónde sale |
|---|---|---|
| Normal | Remitente y asunto. | `from`, `subject` de `EmailPush`. |
| Contenido oculto en el teléfono (ajuste del sistema o de la app) | "N correos nuevos", sin remitente ni asunto. | La app cuenta sus avisos; en iOS, el texto de reemplazo de la categoría. `emailCount` da el total sin leer para la insignia. |
| Operador con `MUU_PUSH_CONTENT=none` | Lo mismo: solo la cantidad. | El aviso no trae `from` ni `subject`. |
| La app no pudo descifrar a tiempo | "Correo nuevo" (relleno). | Cadenas de la app. |

| `MUU_PUSH_CONTENT` | Qué viaja (siempre cifrado) |
|---|---|
| `summary` (por defecto) | Lo pedido en `properties`: como máximo remitente y asunto. |
| `none` | Solo `id`, `threadId`, `mailboxIds`, `receivedAt`, y `"muu:redacted": true`. En la primera versión la app **no** pide el resto a su Muu desde la extensión (§12, C-9): muestra la cantidad. |

- **El texto del cuerpo no viaja nunca** (P-19): el servidor no ofrece `preview`, así que ni un cliente modificado puede pedirlo. *Agregarlo después:* sería una entrada más en `emailProperties`; la app instalada, que no la pide, no cambia.
- La política se aplica **al enviar**, no al suscribir (consecuencia de P-3).
- **Nunca texto en claro**, en ninguna política ni tipo.
- Nombre y dirección del remitente viajan separados, para que la app muestre la dirección cuando el nombre no sea de fiar.

### 6.9 Lo que la app debe cumplir (M11 lo hereda)

El modelo de amenazas de §4 depende de esto. Cada punto es un criterio de aceptación de M11.

1. **Un par `p256dh` y un `auth` nuevos por suscripción**, nunca reutilizados entre servidores ni entre ingresos. Si se reutilizaran, un operador malicioso podría fabricar un aviso que parezca de otra cuenta.
2. **Aceptar solo lo que descifra** con una clave propia; lo demás no produce contenido (en iOS queda el relleno).
3. **Descartar repeticiones:** por suscripción, guardar los últimos 64 `muu:seq` vistos; un valor ya visto se ignora. Aceptar desorden (APNs puede desordenar). Un hueco dispara una sincronización, no un error.
4. **`EmailCount`:** ignorar el que no sea más nuevo que el último procesado.
5. **Crear y renovar la suscripción solo con la app en primer plano**, y no presentar el `PushVerification`.
6. **Renovar el endpoint a los 30 días** (vence a los 90) creando una suscripción nueva y destruyendo la vieja. Quien solo lee avisos y **no abre la app en 90 días deja de recibirlos**, igual que su sesión de dispositivo vence a los 90 días sin uso: se declara, y la app lo avisa al volver a abrirse. En Android, M11 puede renovar desde el servicio en segundo plano.
7. **Al quitar una cuenta:** destruir la suscripción y revocar el registro en el relay; si no hay conexión, reintentar al recuperarla (§10.4).
8. **Vigilar `sessionState`**: si cambia `applicationServerKey`, registrarse de nuevo y recrear (§5.4). Si `muu:state` es `suspended` durante más de un día, recrear.
9. **`session.revoked` es un indicio** (§6.5). Un `@type` o `kind` desconocido es un aviso genérico.
10. **Nunca mostrar texto del cuerpo en un aviso**, ni pedirlo para mostrarlo ahí; con contenido oculto, solo la cantidad (§6.8).
11. **Mostrar siempre algo** ante un aviso de clase visible (FCM baja la prioridad de quien no lo hace).

## 7. Qué dispara un aviso y qué no

### 7.1 Regla general

Hay un candidato cuando `fetchAndStore` **crea** una fila de mensaje con `phase == PhaseIncremental` **y ningún otro mensaje de la cuenta con el mismo `raw_sha256`, incluidas las filas marcadas como borradas, fue creado más de 2 minutos antes** (P-18; el índice ya existe).

La ventana de 2 minutos existe por las copias simultáneas de una misma entrega (`fileinto :copy`, o `keep` más `fileinto`): la pasada puede sincronizar primero la copia de una carpeta que la suscripción no avisa, y con una regla de "primera aparición" a secas la copia de Recibidos nunca sería candidata. Con la ventana, **todas las copias simultáneas son candidatas**; pasa el filtro la que corresponda, y la unicidad por (suscripción, `raw_sha256`) de `push_pending` y `push_alerted` impide el doble aviso. Contar también las filas borradas evita que un pospuesto, cuya fila de origen ya se borró, salga como entrega además de como `mail.returned`.

Las otras dos fases nunca generan candidatos: es una garantía estructural, no un filtro. El candidato se evalúa por suscripción, contra el estado del store en el momento de enviar.

### 7.2 Tabla de supresión

Cada fila es un criterio de aceptación con un test que lleva su nombre.

| # | Caso | Resultado | Mecanismo |
|---|---|---|---|
| S-1 | Sincronización inicial, relleno, resync por cambio de UIDVALIDITY, carpeta nueva descubierta | **Nunca** candidato | La fase (`PhaseRecent`, `PhaseBackfill`). |
| S-2 | Fuera del filtro de la suscripción | No | `emailPush.filter`. La app arma el filtro: por defecto, solo Recibidos (A-M5). |
| S-3 | Correo no deseado, papelera, borradores, enviados, carpeta de pospuestos | No, **aunque el filtro los nombre** | Rol del buzón y `SnoozeMailboxName`. |
| S-4 | Ya leído (`$seen`) al evaluar | No | Estado del mensaje. |
| S-5 | Borrado o movido fuera del filtro antes de enviar | No | Estado del mensaje. Cubre las reglas Sieve y el archivado por silencio. |
| S-6 | Respuesta en una conversación silenciada | No, salvo que una de las salidas de Gmail la deje pasar | La misma `evaluateMuteHatches` del archivador, consultada de nuevo: se suprime aunque el MOVE haya fallado. |
| S-7 | Copia propia de un envío hecho por Muu | No | Las tres condiciones de P-14 a la vez. |
| S-8 | Contenido que ya existía en la cuenta desde más de 2 minutos antes: correo movido o copiado, `fileinto :copy`, pospuesto que despierta | **Nunca** candidato | P-18. Segunda red, por la carrera entre dos pasadas simultáneas: `push_pending` y `push_alerted` son únicos por (suscripción, `raw_sha256`). |
| S-9 | *(absorbida por S-8: el pospuesto despierta con los mismos bytes)* | — | El aviso `mail.returned` lo registra `wakeMessage`, no la entrega. |
| S-10 | Fecha interna más vieja que `MUU_PUSH_FRESH_WINDOW` (10 min) | Sin aviso individual: **un** resumen por cuenta y ciclo (P-15) | Fecha interna. Cubre la caída de `muud`, el watcher mudo y el relay caído. |
| S-11 | Fecha interna más vieja que `MUU_PUSH_CATCHUP_MAX_AGE` (24 h) | Sin aviso; solo se actualiza el contador | Idem. Cubre importaciones y cuentas reactivadas. |
| S-12 | Una pasada trae más de `MUU_PUSH_BULK_THRESHOLD` (20) mensajes a un buzón | Un resumen: el más nuevo y `muu:omitted` | Tamaño del lote. |
| S-13 | Cuenta suspendida, deshabilitada o en borrado | Nada. **Única excepción:** el aviso final de §12, C-6 | El gancho de M1; además, el emisor mira el estado de la cuenta. |
| S-14 | Suscripción no verificada, o sesión que ya no está viva | Nada. **Única excepción:** el aviso final de §12, C-6 | `ActiveDevice` en cada envío. |
| S-15 | Presupuesto de avisos de la suscripción agotado | Se retiene y se junta con el siguiente; nunca se descarta en silencio. **Única excepción:** el aviso final de §12, C-6, que sale igual | Cubo de fichas (§9.3). |

Lo que **sí** avisa: todo correo nuevo sin leer que llega a Recibidos, incluidas listas y boletines (las categorías de Gmail son de la fase de IA); una respuesta a un hilo silenciado dirigida solo al usuario; el correo que uno se manda desde otro cliente; un correo con un Message-ID repetido pero contenido distinto.

Lo que **no** avisa y conviene decir: un correo que el usuario saca de "no deseado" o mueve a Recibidos desde otra carpeta (ya existía).

### 7.3 Pospuestos, envíos fallidos y dispositivos nuevos

- `wakeMessage`, al terminar bien, registra un candidato `mail.returned`. Avisa **aunque esté leído**: es lo que el usuario pidió, y el canon 08 lo confirma ("a reminder arrives when a snoozed email reaches the specified time").
- `failPermanently` registra un candidato `send.failed`.
- M1 registra `device.added` por la interfaz de §12, C-10.
- Los tres pasan por S-13, S-14 y S-15, y solo llegan a las suscripciones que los pidieron en `muuNotices`.

### 7.4 Descartar al leer en otro lado, e insignia

- Cuando la cuenta cambia (la señal existente del broker, con P-17), se marca "contador sucio" en sus suscripciones con `emailCount`. Tras `MUU_PUSH_SILENT_MIN_INTERVAL` (5 min) se manda un `EmailCount` con la foto de §6.4, solo si el número o el conjunto vigente cambiaron respecto de lo último enviado.
- **Android:** mensaje de datos de prioridad normal y colapsable; el servicio de la app quita los avisos sin tocar la red. Con el teléfono dormido puede demorarse. FCM limita además los colapsables a una ráfaga de 20 por dispositivo con una reposición cada 3 minutos; el intervalo de 5 minutos queda por debajo.
- **iOS, con sus límites, sin adornos:**
  - Quitar un aviso ya mostrado exige que la app o su extensión **se ejecuten**. La extensión solo corre con avisos visibles; para un cambio silencioso hace falta un push de fondo.
  - Apple trata el push de fondo como de baja prioridad, no garantiza la entrega y pide no mandar más de "dos o tres por hora". Si el usuario cerró la app a la fuerza, se descarta.
  - Por lo tanto, en iOS el descarte y la baja de la insignia son **de mejor esfuerzo**. La insignia se corrige con certeza en el siguiente aviso visible (la extensión fija el número absoluto de `emailCount`) y al abrir la app.
  - El relay limita la clase silenciosa hacia APNs a 3 por hora por dispositivo y responde 429 con `Retry-After`, que por P-20 afecta solo a esa suscripción; como es una foto, `muud` manda la más nueva cuando puede.
  - Con el teléfono sin conexión, **APNs guarda un solo aviso por app** ("APNs stores only one notification per bundle ID … In most cases, the latest notification is stored", y puede guardarlo "30 days or less" según `apns-expiration`). Al volver llega, como mucho, el último; `muu:seq` le indica a la app que debe sincronizar. Apple avisa además que puede reordenar los avisos a un mismo dispositivo: por eso §6.9 pide aceptar desorden.

## 8. Entrega durable

### 8.1 Tablas y recorrido

```
fetchAndStore ─(transacción del mensaje, en un savepoint)→ push_candidates [held]
commitBatch termina (hilos + silencio) ──────────────────→ push_candidates [ready]
evaluador: por cada suscripción activa de la cuenta, §7 → push_pending
emisor: por suscripción, arma y cifra → POST → 2xx: borra push_pending, anota push_alerted
```

- **Acople con el sync (P-21).** `InsertMessages` gana un parámetro opcional: una función que corre dentro de su transacción, **en un savepoint**. Si esa función falla (tabla ausente, error de datos, lo que sea), se deshace el savepoint, se registra un error y se cuenta en una métrica; **el lote de correo se confirma igual**. `push_candidates` no tiene claves foráneas a nada que pueda faltar. Criterio de aceptación: con las tablas de push rotas, el sync sigue.
- El candidato nace `held` porque todavía no se sabe a qué hilo pertenece ni si el silencio lo archivará; pasa a `ready` cuando `commitBatch` termina. Un `held` de más de 30 s (el proceso murió en el medio) se promueve solo.
- No se escriben candidatos para cuentas sin suscripciones activas (conjunto en memoria, refrescado cada 5 s y al crear una suscripción).
- El evaluador y el emisor se despiertan por señal en proceso; un barrido cada 5 s es la red de seguridad.
- **El emisor no mantiene una transacción abierta durante el POST.** Reclama la suscripción con un arriendo (`lease_until = now() + 15 s`, en un `UPDATE … RETURNING` que salta las arrendadas) y lo libera al terminar: un solo envío en curso por suscripción, en orden, y una que falla no frena a las demás. El gancho de M1 (§12, C-6) nunca espera un bloqueo de fila. Un envío ya en vuelo cuando se revoca la sesión puede completarse: es el único caso, y dura como máximo el tiempo límite de envío.
- **Suscripción destruida a mitad de envío:** sus `push_pending` y `push_alerted` se van por cascade; el resultado del envío en curso se descarta sin error.

### 8.2 Cabeceras por clase

| | Visible | Silencioso |
|---|---|---|
| Contenido | `EmailPush`, `MuuNotice`, `PushVerification` | `EmailCount` |
| `Urgency` | `high` (`normal` si la suscripción lo pidió) | `low` |
| `TTL` | `MUU_PUSH_ALERT_TTL` (48 h); verificación: 300 s | `MUU_PUSH_SILENT_TTL` (24 h) |
| `Topic` | ninguno (P-8) | constante por suscripción: 22 caracteres base64url derivados de un secreto de la fila |
| Juntado | por ciclo, dentro de un `EmailPush` | por nivel: siempre la última foto |
| `Content-Type` / `Content-Encoding` | `application/json` / `aes128gcm` | igual |

### 8.3 Respuestas del servicio de push

| Respuesta | A quién afecta | Acción |
|---|---|---|
| 200-299 | — | Entregado al servicio. |
| 404, 410 | la suscripción | **Destruirla.** RFC 8030 §7.3: 404 es una suscripción vencida; APNs y Apple Web Push usan 410. |
| 429 | **la suscripción** (P-20) | Esperar `Retry-After` (tope 1 h), **solo para la clase del envío rechazado** (`next_visible_at` o `next_silent_at` de esa fila): un 429 a un contador silencioso, que en iOS es lo normal a partir del cuarto por hora, **nunca demora un aviso visible**. Cumple RFC 8620 §7.2 ("MUST … reduce the frequency of pushes") donde corresponde. |
| 429 con `code: relay.rate_limited_key` | el origen | El tope es de la clave de la instalación: se pausa el origen según `Retry-After` y se reduce la concurrencia. |
| 403 con `code: relay.key_mismatch` | **la suscripción** | Su endpoint se selló con otra clave: es un problema de esa suscripción y de nadie más. Se destruye (si estaba `pending`, como verificación fallida). **No cuenta para el interruptor.** |
| 401; 403 con `relay.vapid_invalid` o `relay.key_blocked`; 403 sin cuerpo legible | **el origen** | Antes de contarlo, se firma un JWT nuevo y se reintenta **una** vez (cubre el reloj atrasado de §5.4). Si persiste, es un problema de la instalación entera: **no se descarta nada**, falla del origen (interruptor, reintento con espera) y alerta. |
| Cualquier respuesta a un envío de **verificación** | la suscripción | Nunca cuenta para el interruptor del origen: quien crea suscripciones no puede pausar los avisos de los demás. Un 403 no se reintenta (RFC 9749 §6). |
| 400, 413 | el envío | Error nuestro en ese pedido: se reintenta hasta 3 veces por si era transitorio y después **ese** aviso se descarta, contado y registrado con el `code`. |
| 503 **con** `Retry-After` | la suscripción, las dos clases | Es la plataforma del teléfono la que no está disponible, no el relay: se espera lo indicado (tope 1 h) y **no cuenta para el interruptor**, para que una caída de Apple no pause a los Android. Hacia APNs son 15 minutos (§10.5). |
| Otros 5xx, error de red, tiempo agotado (10 s) | la suscripción (las dos clases) y, si se repite, el origen | Reintento con espera creciente. |
| Redirección | el envío | No se sigue nunca; cuenta como 400. |

- **Las esperas se guardan por clase.** Cada suscripción tiene dos relojes, `next_visible_at` y `next_silent_at`. Un 429 mueve solo el de su clase; una falla de red o un 5xx, los dos. Sigue habiendo un solo envío en curso por suscripción.
- **Espera creciente:** 5 s, 15 s, 1 min, 5 min, 15 min, 1 h (tope), con ±20 % de azar; un `Retry-After` la reemplaza.
- **Interruptor por origen:** tras 5 fallos seguidos **de origen** (red, 5xx, o los 401 y 403 de la fila correspondiente; nunca `relay.key_mismatch` ni un envío de verificación) hacia un mismo host, ese host se pausa 30 s (creciente hasta 5 min) y se prueba con un solo pedido; al volver, la concurrencia sube de a poco (máximo 8 pedidos a la vez).
- **`suspended` tiene salida.** Una suscripción pasa a `suspended` tras 5 avisos descartados seguidos (400 o 413). **Sigue intentando sola**, un aviso por vez, con espera de 1 h que crece hasta 24 h; el primer 2xx la devuelve a `active`. La app lo ve en `muu:state` y puede recrear (§6.9). Lo retenido sale después como resumen (S-10) o como contador (S-11): nada se pierde en silencio.
- Una suscripción que falla sin pausa durante `MUU_PUSH_DEAD_AFTER` (30 días) se destruye.

### 8.4 Escenarios

| Escenario | Qué pasa |
|---|---|
| `muud` se reinicia | Todo está en PostgreSQL. Un envío en curso puede repetirse; el teléfono no duplica (`muu:seq`, y el identificador del aviso es el `id` del correo). |
| `muud` cae una hora | Al volver, la pasada de reconexión trae el correo; por S-10 sale un resumen por cuenta. |
| El relay cae horas | Lo pendiente espera. El interruptor evita miles de tiempos agotados. Al volver, lo atrasado sale como resumen y lo de más de un día solo como contador. |
| El relay rechaza la clave de la instalación (403) | Nada se descarta; alerta al operador; al resolverse, lo mismo que en la fila anterior. |
| Un usuario con una lista ruidosa pasa el tope del relay | Solo su suscripción espera; sus avisos se juntan. Los demás usuarios no lo notan. |
| El teléfono está apagado días | Decide APNs o FCM según el `TTL`. APNs guarda un solo aviso por app (§7.4). FCM guarda hasta 100 mensajes no colapsables y después avisa a la app que hubo descarte. |
| El usuario quitó la cuenta sin conexión | El relay rechaza el endpoint revocado con 404 y `muud` destruye la suscripción (§10.4). |

### 8.5 Presupuesto de latencia

| Tramo | Objetivo | Estado |
|---|---|---|
| Entrega IMAP → fila en el store | ≈ 500 ms de mediana | **medido** (watcher contra Dovecot real; SSE de punta a punta 671-942 ms) |
| Fila → candidato `ready` → cifrado → POST aceptado | p95 ≤ 500 ms | a medir |
| Dentro del relay (verificar, abrir, APNs o FCM) | p95 ≤ 300 ms | a medir |
| APNs o FCM → teléfono | fuera de nuestro control | a medir en dispositivos (§19) |
| **Entrega SMTP → aviso visible, buena red** | **p50 ≤ 2 s, p95 ≤ 5 s** | meta del hito |

## 9. SSRF, allow-list y cuotas

### 9.1 Allow-list

`MUU_PUSH_ALLOW`, lista separada por comas. Por defecto, `@relay`.

| Entrada | Significado |
|---|---|
| `@relay` | El relay del publicador. Su host queda fijado dentro de cada release y **no se redefine por configuración**; se decide junto con el dominio de la app (D-S1 de la otra spec). |
| `nombre=host` | Un host exacto, puerto 443. Así se agrega el relay de un build comunitario o un distribuidor UnifiedPush. |
| `nombre=*.sufijo` | Cualquier subdominio. |
| `nombre=host:puerto` | Otro puerto, explícito. |
| `…;private` | Permite que ese host resuelva a una dirección privada. Decisión explícita del operador, anotada en el log de arranque. |

- Un operador que no quiere hablar con el publicador pone la lista sin `@relay`.
- `nombre` es la etiqueta de métricas; nunca se usa un host como etiqueta.
- **Al arrancar, `muud` escribe una línea en el log** con los hosts a los que queda autorizado a conectarse por push.

### 9.2 Reglas de conexión (`internal/netguard`, P-16)

Fundamento: RFC 8620 §8.6 ("The server MUST ensure the URL is externally resolvable to avoid server-side request forgery").

- Al **crear**: esquema `https`, host en la lista, puerto permitido, sin usuario ni fragmento. Fallo → `invalidProperties` sobre `url`.
- Al **conectar**, cada vez: se resuelve el nombre, se vetan **todas** las direcciones devueltas con los rangos actuales y se marca la dirección vetada, sin segunda resolución.
- **Sin redirecciones**, sin `http`, TLS 1.2 o superior con verificación normal.
- Respuesta: se leen como máximo 4 KiB (para el `code` del relay) y se descartan; nunca llegan al cliente JMAP.
- El cliente HTTP de push es propio (HTTP/2 permitido).
- La URL completa **nunca se escribe en un log** ni en una métrica.

### 9.3 Cuotas (RFC 8620 §8.6: limitar cantidad y ritmo de creación)

Los valores de `muud` quedan **por debajo** de los del relay (§10.6), para que en operación normal el relay nunca tenga que contestar 429.

| Límite | `muud`, por defecto | Relay |
|---|---|---|
| Suscripciones por sesión | 2 (una, más la de recambio) | — |
| Suscripciones por cuenta | **2 × `MUU_DEVICE_SESSIONS_PER_ACCOUNT`** (derivado, sin variable propia) | — |
| Creaciones | 5 por hora por sesión, 20 por hora por cuenta → `rateLimit` | — |
| Verificaciones salientes | 30 por minuto por host de destino y por cuenta | — |
| Verificaciones **fallidas**, toda la instalación | 60 por hora; superado, crear una suscripción da `rateLimit` hasta que baje | 100 respuestas de token inválido por hora por origen (§10.6) |
| Avisos visibles por suscripción | ráfaga de 10, una ficha cada 90 s (**40 por hora**) | ráfaga de 20, 60 por hora |
| Avisos silenciosos por suscripción | uno cada 5 min (**12 por hora**) | 12 por hora por endpoint; **por dispositivo**, 3 hacia APNs y 12 hacia FCM |

El único desajuste que queda es deliberado: `muud` no sabe si un endpoint es de iOS, así que hacia APNs el relay contesta 429 a partir del cuarto silencioso por hora, y esa suscripción se ajusta sola con `Retry-After`. El relay publica sus límites vigentes en `GET /v1/status`.

## 10. El relay (M3)

Binario `cmd/muu-relay`, paquete `internal/relay`. Un test de arquitectura fija que **no importa** `internal/store`, `internal/jmap*`, `internal/sync` ni `internal/imap`.

### 10.1 El endpoint sellado

```
https://relay.example.com/p/v1/<kid>.<base64url( nonce(12) ‖ AES-256-GCM(clave[kid], datos, aad) )>
```

- `datos`: plataforma (`apns`, `apns-sandbox`, `fcm`); **identificador de la app** (el del paquete, tal cual, hasta 100 bytes; el relay solo acepta los de `RELAY_APNS_TOPICS` y `RELAY_FCM_PACKAGES`, y sumar una segunda app es sumar un valor ahí); vencimiento; id de registro (16 bytes aleatorios); clave pública VAPID autorizada (65 bytes); token del dispositivo.
- `aad`: la versión de la ruta (`v1`) y el `kid`. Una cápsula no se puede presentar bajo otra versión ni otra clave.
- Normalmente entre 250 y 450 caracteres. **El relay no entrega un endpoint de más de 2048 bytes** (el máximo que acepta `muud`, §5.2): el registro se rechaza con `400`, en vez de fabricar un endpoint que todo servidor rechazaría después. Vence a los `RELAY_ENDPOINT_LIFETIME` (90 días).
- Las claves de sellado van en un keyring con `kid`: rotar es agregar una clave y retirar la vieja pasado el plazo de vida.

**Cómo se ata un token a una clave VAPID sin cuentas:** la clave va dentro de la cápsula. Un pedido se acepta solo si trae un JWT VAPID válido firmado por **esa** clave. Es la "suscripción restringida" de RFC 8292 §4, sin tabla.

### 10.2 API de entrega (la usa `muud`; es Web Push estándar)

`POST /p/v1/<cápsula>` con `TTL` (obligatorio), `Urgency`, `Topic` (opcional), `Content-Encoding: aes128gcm`, `Authorization: vapid t=…, k=…`, y un cuerpo de hasta `RELAY_MAX_BODY` (2048) bytes.

Orden de las comprobaciones: tamaño y cabeceras → abrir la cápsula → vencimiento → lista de revocación → `k` igual a la clave sellada → lista de claves bloqueadas → JWT (firma ES256, `aud` exactamente igual al origen del relay, `exp` en el futuro y a no más de 24 h, tolerancia de 60 s; se cachea el resultado por JWT) → límites → APNs o FCM.

| Respuesta | `code` | Cuándo |
|---|---|---|
| 201 | — | APNs o FCM aceptó. |
| 400 | `relay.bad_request` | Falta `TTL`, codificación distinta de `aes128gcm`, cabecera inválida. |
| 401 | `relay.vapid_missing` | Sin `Authorization`. |
| 403 | `relay.vapid_invalid` · `relay.key_mismatch` · `relay.key_blocked` | JWT inválido; clave distinta de la sellada; clave bloqueada por abuso. |
| 404 | `relay.endpoint_unknown` | Cápsula ilegible, vencida o revocada. Un solo código, para no dar un oráculo. |
| 410 | `relay.device_gone` | La plataforma dice que el token ya no sirve. |
| 413 | `relay.too_large` | Cuerpo mayor que el tope. |
| 429 | `relay.rate_limited` | Tope **de ese endpoint**, o 429 de la plataforma para ese dispositivo. Con `Retry-After`. |
| 429 | `relay.rate_limited_key` | Tope **de la clave** de la instalación. Con `Retry-After`. |
| 502 | `relay.provider_error` | La plataforma respondió algo inesperado. |
| 503 | `relay.unavailable` | Plataforma caída, credencial del relay rechazada, o relay saturado. Con `Retry-After`. |

Los errores son `application/problem+json` con `code` estable (A-M8). `muud` decide por el número de estado, con **una** excepción: distingue los dos 429 por el `code` (P-20). Un 429 sin cuerpo legible se trata como de la suscripción.

### 10.3 Registro (lo usa la app) — directo en la primera versión

- `POST /v1/registrations` `{ platform, app, token, vapidKey }` → `200 { endpoint, expiresAt, revokeToken }`. El relay no guarda nada: `revokeToken` es `HMAC(clave del relay, id de registro)`.
- `DELETE /v1/registrations` `{ endpoint, revokeToken }` → el id de registro entra en la lista de revocación hasta su vencimiento.
- `GET /v1/status` → versión, límites vigentes, formas de registro admitidas y, si la hay, fecha de retiro.

**Qué protege del abuso, sin prueba de posesión:**

| Protección | Efecto |
|---|---|
| El token de dispositivo no es público, y `muud` nunca lo ve | El atacante tiene que haberlo sacado del propio teléfono. |
| La plataforma rechaza tokens de otras apps | El relay del publicador solo alcanza instalaciones de la app del publicador. |
| Registro: 10 por hora por IP, 6 por hora por token | Acota la fabricación de endpoints. |
| El registro valida la forma del token (§10.6) | Un token inventado con otra forma no llega a Apple ni a Google. |
| Tope de respuestas de token inválido por origen (§10.6) | Protege la conexión del relay con Apple, que se cierra ante muchos `BadDeviceToken`. |
| Avisos visibles: 60 por hora por endpoint, y **120 por hora por token** sumando todos sus endpoints | Acota la molestia aunque el atacante registre varios. |
| El atacante no tiene las claves del teléfono | Solo puede mostrar el relleno ("Correo nuevo"), nunca contenido. |
| Lista de claves bloqueadas | Corta de raíz a una clave denunciada. |
| Vencimiento a 90 días | Nada es para siempre. |

Residuo declarado: quien tenga el token de otro puede molestarlo con relleno, dentro de esos topes, hasta que el publicador bloquee su clave.

**Cómo se agrega después la prueba de posesión (o atestación como señal) sin romper apps instaladas:** como `POST /v2/registrations`, con cápsulas bajo `/p/v2/`. El diseño de la v1 de esta spec queda como punto de partida: el relay manda un desafío por push silencioso al token y solo entrega el endpoint a quien lo devuelve; exige antes la medición 3 de §19. Las apps viejas siguen usando `/v1`, que el relay puede limitar más y retirar con fecha (`GET /v1/status` la anuncia); como toda cápsula vence a los 90 días, retirar `/p/v1/` no deja endpoints huérfanos. Nada de esto toca a `muud`, para el que el endpoint es una URL opaca.

### 10.4 Revocación

Único estado: `(sha256(id de registro), vence)`. Sin tokens, sin claves, sin IPs. **En la primera versión, un archivo de solo agregar y una sola instancia del relay.** Existe por un caso concreto: el usuario quita la cuenta sin conexión, el `PushSubscription/set destroy` no llega nunca y el servidor seguiría avisando a un teléfono que ya no puede descifrar, donde iOS mostraría el relleno. La app revoca en el relay cuando recupera la conexión, y el siguiente envío de `muud` recibe 404.

*Agregar después varias instancias:* la lista pasa a una tabla compartida (`RELAY_DATABASE_URL`), consultada cada 30 s y cacheada; el camino de entrega no cambia y sigue sin tocar la base. Ni la app ni `muud` lo notan.

### 10.5 APNs y FCM

**APNs** (HTTP/2 con TLS 1.2 o superior, `api.push.apple.com:443`; `api.sandbox.push.apple.com` para builds de desarrollo):

| Aspecto | Regla |
|---|---|
| Autenticación | Por token: clave `.p8`, ES256, `kid` = id de clave, `iss` = id de equipo. El token se renueva cada 50 minutos: Apple rechaza los de más de una hora y penaliza renovar más de una vez cada 20 minutos (`TooManyProviderTokenUpdates`, 429). |
| Claves y entornos | **Una clave puede servir a un solo entorno.** Apple restringe las claves de equipo nuevas a Sandbox o a Production (las viejas sirven a ambos, y Apple recomienda no depender de eso). El relay no pide declarar a qué entorno sirve cada clave: ante un 403 de credencial (por ejemplo `BadEnvironmentKeyIdInToken`) prueba la siguiente clave configurada y **recuerda, por entorno, cuál funciona**. Si ninguna sirve, pausa ese entorno un minuto, alerta y responde 503. |
| Clase visible | `apns-push-type: alert`, `apns-priority: 10`; carga `{"aps":{"alert":{"title-loc-key":"…","loc-key":"…"},"mutable-content":1,"sound":"default"},"muu":{"v":1,"m":"<cuerpo en base64url>"}}`. `mutable-content` y una alerta visible son la condición para que corra la extensión. |
| Clase silenciosa | `apns-push-type: background`, `apns-priority: 5` (con 10 es un error); carga `{"aps":{"content-available":1},"muu":{…}}`. |
| `TTL` → `apns-expiration` | ahora + TTL; 0 = un solo intento, sin guardar. |
| `Topic` → `apns-collapse-id` | Como máximo 64 bytes; el `Topic` de Web Push tiene 32 caracteres. |
| 410 `Unregistered` / `ExpiredToken`; 400 `BadDeviceToken` / `DeviceTokenNotForTopic` | → 410 a `muud`. Apple pide no reintentar ninguno. |
| 403 `ExpiredProviderToken` / `InvalidProviderToken` | Es un problema **del relay**: renovar el token o probar la siguiente clave (fila "Claves y entornos"); alerta; **503** a `muud` (nunca 403, que `muud` leería como propio). |
| 429 `TooManyRequests` | → 429 `relay.rate_limited`, con `Retry-After` (un minuto si Apple no dice otra cosa). |
| 500, 503 (respuesta HTTP de Apple) | → 503 con **`Retry-After: 900`**. Apple es explícito: "After 15 minutes, you can retry JSON payloads that receive response status codes that begin with 5XX. While retrying, you may employ a back-off technique." No hay en su texto un reintento más corto que sea seguro, ni siquiera para `Shutdown`, así que no se inventa uno. Consecuencia asumida: ese aviso llega 15 minutos tarde y, por S-10, como resumen con el correo más nuevo. Solo afecta al aviso que recibió el 5xx; los demás se siguen intentando. Una métrica cuenta estos casos para revisar la decisión con datos. |
| Falla sin respuesta HTTP (red, conexión cerrada, tiempo agotado) | → 503 con `Retry-After: 30`. El texto de Apple habla de respuestas 5XX; esto no lo es. |
| Conexiones | Persistentes y reutilizadas; PING tras una hora sin uso. **Una conexión distinta por clave y por entorno**: Apple ata la conexión a la primera clave que la usa (`UnrelatedKeyIdInToken`: "Open a new connection") y no admite tokens de más de una cuenta de desarrollador por conexión. Al rechazarse una credencial se cierran las conexiones de esa clave. |
| Rotación de claves | Apple permite **dos claves de equipo por entorno**. Con claves restringidas por entorno, rotar producción sin soltar sandbox pide tres o cuatro a la vez: el relay acepta una **lista** (`RELAY_APNS_KEYS`), no solo principal y secundaria. Se agrega la nueva, el relay empieza a usarla cuando la vieja deja de servir o se quita, y se revoca la vieja. |

**FCM** (`POST https://fcm.googleapis.com/v1/projects/<proyecto>/messages:send`, alcance OAuth `https://www.googleapis.com/auth/firebase.messaging`):

| Aspecto | Regla |
|---|---|
| Autenticación | Token de acceso obtenido con la cuenta de servicio (JWT RS256), hecho con la biblioteca estándar. Dos credenciales configurables para rotar. |
| Mensaje | **Solo `data`** (`{"v":"1","m":"<base64url>"}`), sin bloque `notification`: así el servicio de la app siempre se ejecuta y descifra. |
| Clase visible | Prioridad `HIGH`. Firebase dice que estos mensajes "should result in user-facing notifications" y que, si no, "may be deprioritized", mirando 7 días por instalación. Por eso la app siempre muestra algo. |
| Clase silenciosa | Prioridad `NORMAL` y `collapse_key` constante (FCM admite 4 claves por dispositivo: se usa una). Los colapsables tienen además una ráfaga de 20 por dispositivo con una reposición cada 3 minutos. |
| `TTL` | Hasta 2.419.200 s (4 semanas). |
| `UNREGISTERED` (404), `SENDER_ID_MISMATCH` (403) | → 410. |
| `QUOTA_EXCEEDED` (429) | → 429; espera inicial de al menos un minuto si no hay `Retry-After`. |
| `UNAVAILABLE` (503), `INTERNAL` (500) | → 503. |
| Cuotas | 600.000 mensajes por minuto por proyecto; 240 por minuto y 5.000 por hora a un mismo dispositivo. |

### 10.6 Límites

Con una sola instancia, los límites en memoria son exactos.

| Límite | Valor por defecto |
|---|---|
| Avisos visibles por endpoint | ráfaga de 20, 60 por hora |
| Avisos visibles por token (todos sus endpoints) | 120 por hora |
| Avisos silenciosos **por dispositivo** | 3 por hora hacia APNs (la guía de Apple); 12 por hora hacia FCM (por debajo de su reposición de colapsables, una cada 3 minutos por app y dispositivo). El tope es del dispositivo, no del endpoint: un teléfono con tres cuentas tiene tres endpoints y un solo presupuesto. |
| Avisos silenciosos por endpoint | 12 por hora |
| Pedidos por clave VAPID | 5 por segundo sostenidos, ráfaga de 300: con los supuestos de §10.7, unos 8.000 dispositivos activos por servidor. Es el tope de uso de D-P3 y se publica como política; superarlo da `relay.rate_limited_key`. |
| Registro | 10 por hora por IP, 6 por hora por token |
| Formato del token al registrar | APNs: pares hexadecimales, cualquier cantidad. Apple pide "Don't make assumptions about device token size", así que **no hay mínimo ni máximo propios**: el único tope es que el endpoint resultante entre en 2048 bytes (§10.1). FCM: 32 a 4096 caracteres del alfabeto de sus tokens. Lo demás, `400`. |
| Respuestas de token inválido (`BadDeviceToken`, `INVALID_ARGUMENT` sobre el token) | 100 por hora **por dirección de origen**, en memoria; superado, ese origen recibe `relay.rate_limited_key` durante 10 minutos. No se bloquea la clave (ver abajo). |
| Global | concurrencia acotada; pasado el tope, 503 |

Una clave abusiva entra en `RELAY_DENY_KEYS_FILE` y recibe `relay.key_blocked`. El archivo acepta, una por línea, la clave pública completa **o su huella** (los primeros 32 caracteres hexadecimales del SHA-256 de la clave sin comprimir), que es lo único que el relay registra: quien bloquea no necesita haber visto nunca la clave entera. Para bloquearla alguien tuvo que ver qué clave abusa: el relay cuenta pedidos por huella de clave en memoria y, al superar el tope, registra **la huella** (nunca la IP ni la ruta). La declaración de privacidad lo dice (§10.9).

**Por qué no se bloquea sola una clave que acumula tokens inválidos.** Se evaluó y se descartó: una clave de usar y tirar no cuesta nada (el bloqueo no frena al atacante que empuja directo contra el relay), y la clave de un servidor legítimo es de **todos** sus usuarios (unas pocas cuentas creando suscripciones con tokens basura dejarían sin avisos a la instalación entera: la misma denegación cruzada que P-20 cierra). En su lugar: la validación de formato al registrar, el tope por dirección de origen, con pausa corta y sin registro de la dirección, y el tope de verificaciones fallidas de `muud` (§9.3), que mantiene a un servidor legítimo por debajo de ese tope. El bloqueo manual de una clave denunciada sigue existiendo.

### 10.7 Operación

- **Primera versión: una instancia**, con el camino de entrega sin estado, y una segunda en frío que se levanta a mano (pierde solo las revocaciones posteriores a la última copia del archivo, que se copia cada minuto).
- **Metas internas, no promesas:** p95 agregado ≤ 300 ms; disponibilidad del 99,9 % como objetivo de operación. **No se firma ningún nivel de servicio** (D-P3). Una caída breve demora y no pierde, porque la cola es de `muud`.
- **Monitoreo y alertas:** tasa de errores por plataforma y razón; errores de credencial de proveedor (alerta inmediata); edad del token de proveedor; vencimiento de certificados; saturación; un sondeo de punta a punta contra un dispositivo de prueba.
- **Qué escribe:** contadores agregados y huellas de claves que superan el tope. **Nunca** la ruta del pedido (contiene la cápsula), tokens, claves VAPID completas ni direcciones IP; tampoco su balanceador o proxy. Un test lo demuestra (R5) y es condición de D-P4.
- **Capacidad** (estimaciones: 40 avisos visibles y 10 silenciosos por dispositivo y día, ≈ 6 KB de tráfico total por aviso; nada de esto está medido):

| Dispositivos | Avisos por día | Promedio por segundo | Tráfico por mes |
|---|---|---|---|
| 1.000 | 50.000 | 0,6 | ≈ 9 GB |
| 10.000 | 500.000 | 6 | ≈ 90 GB |
| 100.000 | 5 millones | 58 (picos ≈ 300) | ≈ 900 GB |
| 1.000.000 | 50 millones | 580 (picos ≈ 3.000) | ≈ 9 TB |

  Una instancia chica cubre con holgura los dos primeros escalones, que son los de la beta. El tercero pide la segunda instancia (§10.4). El costo real es el ancho de banda, consecuencia de P-2.

### 10.8 Relay propio, UnifiedPush y continuidad

- **Builds comunitarios.** Quien compila su propia app tiene su propio identificador y sus propias claves de APNs y FCM, y corre su propio `muu-relay`. El operador agrega ese host a `MUU_PUSH_ALLOW`. La guía va en `deploy/README.md`.
- **UnifiedPush, sin relay.** En Android, la app recibe de su distribuidor un endpoint Web Push y lo usa directamente como `url`. `muud` manda el mismo cuerpo cifrado (RFC 8291 es obligatorio en UnifiedPush AND_3.1.0; VAPID es opcional). No intervienen el publicador ni Google. El operador debe permitir el host del distribuidor.
- **Si el relay se discontinúa.** Los avisos de la app oficial dejan de llegar en iOS: las claves son del publicador. Lo que sí se diseña: (1) `GET /v1/status` devuelve, y toda respuesta puede llevar, una fecha de retiro (`Sunset`, RFC 8594); `muud` la expone como métrica y en el log, y la app la muestra; (2) con la app abierta todo sigue funcionando por JMAP; (3) en Android queda UnifiedPush; (4) el relay es software libre; (5) el plazo de aviso previo es D-P3.

### 10.9 Declaración de privacidad (borrador; la firma es D-P4)

> El relay recibe avisos cifrados que no puede leer y los entrega al servicio de notificaciones de tu teléfono. No guarda una lista de dispositivos, direcciones de correo ni servidores. Para funcionar ve la dirección IP del servidor de correo que envía cada aviso y el momento en que lo envía; **no escribe esas direcciones en ningún registro**. Si un servidor supera el uso permitido, anota un identificador de la clave de ese servidor (no su dirección) y lo conserva **como máximo N días**.

N es parte de D-P4. La declaración **no se firma** hasta que R5 exista y su test demuestre lo que afirma.

## 11. ¿Sirve para Web Push en la PWA?

Sí, sin cambios de diseño. **No se construye nada de esto en la primera versión**: ni el preset `@webpush`, ni `sub` en el JWT.

| Requisito de un navegador | Estado |
|---|---|
| `applicationServerKey` para `pushManager.subscribe` | Es la clave de la capability `webpush-vapid`. |
| RFC 8030, 8291 y 8292 | Es exactamente lo que `muud` emite. |
| Cuerpo ≤ 4096 bytes | 2048. |
| Mostrar siempre un aviso (Safari retira el permiso si no) | Una suscripción de navegador pide solo `emailPush` y `muuNotices`, sin `emailCount`: nunca recibe la clase silenciosa. |
| Sesión | Necesita la sesión de navegador de la fase C de credenciales (P-5). |

*Agregarlo después:* un preset `@webpush` en la allow-list (los hosts de los navegadores; Apple pide permitir `*.push.apple.com`) y una variable de contacto para `sub`, que Mozilla exige y Apple valida. Es configuración y código de servidor; no afecta a la app. Falta además el manejador `push` del service worker, la interfaz y la decisión de producto.

## 12. Contrato con M1

Lo que M2 necesita de `L2-device-sessions.md` §7, conciliado punto por punto. M2 no especifica sesiones. Los nombres de Go son los de M1.

| # | Qué | Cómo queda |
|---|---|---|
| **C-1** | Id de sesión | La clave foránea de `push_subscriptions.session_id` apunta a `sessions.id`, con `ON DELETE CASCADE`. El id que se muestra es `sessions.public_id` (`dv_…`). El cascade **no alcanza**: una sesión revocada vive 30 días como lápida; M2 actúa por el gancho. |
| **C-2** | Tipo de sesión | `Info.Kind`. Solo `device` puede suscribirse (P-5). |
| **C-3** | Alcance | `https://github.com/GrupoNU/muu/ns/scope/push`. La tabla método → alcance de §5.1 vive en M1 §5.11 y gana sobre la de capabilities. Sin el alcance: `forbidden`, y la sesión no ve ninguna de las dos capabilities de push. |
| **C-4** | Cuentas del ingreso (A-M7) | `Info.Accounts() []int64`. M2 valida las claves de los mapas al crear y **vuelve a comprobar al enviar**; no necesita ningún evento. En la primera versión el conjunto tiene un elemento; el modelo no lo supone. |
| **C-5** | *(eliminado)* | `expires` no se deriva de la sesión (§5.2). El vencimiento por inactividad o por techo llega por el gancho, con `idle_expired` o `max_lifetime`. |
| **C-6** | El gancho | `session.RevocationHook.DeviceRevoked`, que M1 llama **después** del commit de la revocación, al menos una vez, con reintento hasta que devuelva nil. M1 garantiza que **la lápida no se purga mientras `hook_done_at` sea NULL**. Detalle abajo. |
| **C-7** | ¿Sigue viva? | `ActiveDevice(ctx, sessionID)` en cada envío. "Viva" = no revocada **y** dentro de la inactividad y del techo, **calculado en el momento**; no depende del barrido de 5 min de M1. (`sessions.expires_at` es el vencimiento del access token y no interviene.) |
| **C-8** | Resumen para "Tus dispositivos" | Interfaz opcional de M2 hacia M1 (`SubscriptionSummary`), nula por defecto. **Fuera de la primera versión.** Agregarla después es interno al servidor. |
| **C-9** | La extensión de iOS y la política `none` | **No usa la sesión DPoP**: compartir esa clave con la extensión obligaría a debilitarla para todo el ingreso, y dos procesos refrescando tokens pueden cerrar la sesión. **Primera versión:** con `none` la app muestra solo la cantidad (§6.8). *Después:* un secreto de lectura propio y mínimo, devuelto por `PushSubscription/set`, que solo permite leer las propiedades de `emailProperties` de correos ya avisados a esa suscripción, junto con un valor de un solo uso que viaja dentro del aviso cifrado; muere con la suscripción. Es una propiedad nueva que una app vieja ignora. Android no tiene el problema. |
| **C-10** | `device.added` | `session.NoticeSink.Enqueue(ctx, accountID, exceptSessionID, kind, data)`, que M2 implementa. M1 la llama **después** del commit de la sesión; es de mejor esfuerzo y su error se registra y no afecta al ingreso. El aviso por correo de M1 sí nace en la transacción de la sesión. Con el push apagado no hace nada. El mismo texto está en `L2-device-sessions.md`. |
| **C-11** | Migraciones y clave maestra | `0017` y `0018` son de M1; M2 empieza en `0019`. `muuctl key rotate` (de M1) reescribe además `secret_sealed` y `private_key_sealed`. |
| **C-12** | Auditoría | Las filas de auditoría de push guardan la dirección de la casilla **copiada** en el momento, no por join: una lápida puede haber perdido su cuenta. |

**C-6 en detalle.**

1. `DeviceRevoked(ev)` **no envía nada**. En una transacción: marca `closing` todas las suscripciones de `ev.SessionID`; si corresponde un aviso final, lo encola; devuelve nil. Es idempotente y tarda milisegundos (M1 le da 5 s).
2. Corresponde aviso final (`MuuNotice` `session.revoked`) solo si `ev.Wipe` es verdadero, o si `ev.Reason` es `user_revoked` o `admin_revoked`. **Nunca** con `user_signed_out` (ese teléfono ya lo sabe). Con cualquier otra razón, incluidas las que este binario no conoce, no hay aviso.
3. El emisor manda ese aviso como **única excepción** a S-13, S-14, **S-15** y C-7. No lleva `accountId` (§6.5): al borrar una cuenta, `ev.AccountID` es 0 y las filas por cuenta ya se fueron por cascade. Una suscripción `closing` no recibe ningún otro envío nuevo; uno que ya estaba en vuelo puede completarse (§8.1).
4. La suscripción se borra cuando el relay acepta el aviso o a los 5 s de marcada, lo que ocurra primero; sin aviso, de inmediato. Un barrido borra toda `closing` de más de 5 s, por si el proceso murió.
5. Razones de M1 que M2 trata, todas igual salvo por el punto 2: `user_revoked`, `user_signed_out`, `admin_revoked`, `account_suspended`, `account_deleted`, `account_disabled`, `credential_revoked`, `app_password_revoked`, `password_changed`, `refresh_reuse`, `code_reuse`, `idle_expired`, `max_lifetime`, `unknown`. Una razón que no esté en esta lista se registra como `unknown`, para que la etiqueta de la métrica quede acotada. La razón se copia en la métrica y en la auditoría.

Tests de mutación de este contrato: `TestOnlyRevocationNoticeBypassesLiveSessionCheck` (falla si un `EmailPush` sale hacia una suscripción `closing`, o si el aviso final no sale) y `TestRevocationHookDestroysSubscriptions` (se quita la llamada al gancho y debe fallar **aunque exista el cascade**, porque la fila revocada no se borra).

## 13. Migraciones

Una migración, **`0019_push.sql`** (`0017` y `0018` son de M1: la memoria de ingresos y la tabla de sesiones).

| Tabla | Columnas principales |
|---|---|
| `push_vapid_keys` | `id`, `public_key`, `private_key_sealed`, `active`, `created_at`. Como máximo una activa (índice único parcial). |
| `push_subscriptions` | `id`, `session_id` (FK a `sessions.id`, `ON DELETE CASCADE`), `device_client_id`, `service` (nombre de la entrada de la allow-list), `secret_sealed` (url + `p256dh` + `auth` + secreto del `Topic`, sellados con AAD = id), `vapid_key_id`, `state` (`pending`, `active`, `suspended`, `closing`), `closing_at`, `verification_hash`, `verify_attempts`, `expires_at` (el del cliente, o NULL), `email_push` y `email_count` y `notices` (jsonb), `seq`, `last_count` (jsonb), `count_dirty_at`, `last_silent_at`, `rejected_streak`, `failing_since`, `next_visible_at`, `next_silent_at`, `lease_until`, `last_success_at`, `created_at`. |
| `push_subscription_accounts` | `subscription_id`, `account_id` (FK a `accounts`, `ON DELETE CASCADE`). Índice por cuenta. |
| `push_candidates` | `id`, `account_id`, `kind` (`delivery`, `notice`), `notice_kind`, `notice_data` (jsonb), `message_id`, `mailbox_id`, `batch_size`, `except_session_id`, `state` (`held`, `ready`), `created_at`. **Sin claves foráneas** (P-21). |
| `push_pending` | `id`, `subscription_id` (FK, cascade), `account_id`, `kind`, `notice_kind`, `notice_data`, `message_id`, `raw_sha256`, `internal_date`, `created_at`. Único por (suscripción, `raw_sha256`) para entregas. |
| `push_alerted` | `subscription_id` (FK, cascade), `account_id`, `message_id`, `raw_sha256`, `alerted_at`. Se borra al dejar de estar vigente o a los 7 días. |

- Tablas nuevas, vacías: la migración es inmediata también sobre un store poblado.
- **Borrado seguro** (RFC 8620 §7.2): destruir es `DELETE`, y lo secreto estaba sellado; lo que quede en WAL o en un backup es ilegible sin la clave maestra.
- La migración `down` borra las seis tablas.

## 14. Configuración

**`muud`**

| Variable | Por defecto | Significado |
|---|---|---|
| `MUU_PUSH_ENABLED` | ver D-P1 | Activa las capabilities, los métodos y los trabajadores. |
| `MUU_PUSH_ALLOW` | `@relay` | Allow-list (§9.1). |
| `MUU_PUSH_CONTENT` | `summary` | `summary` (remitente y asunto) o `none` (§6.8). |
| `MUU_PUSH_FRESH_WINDOW` | `10m` | S-10. |
| `MUU_PUSH_CATCHUP_MAX_AGE` | `24h` | S-11. |
| `MUU_PUSH_BULK_THRESHOLD` | `20` | S-12. |
| `MUU_PUSH_ALERT_TTL` | `48h` | `TTL` de la clase visible. |
| `MUU_PUSH_SILENT_TTL` | `24h` | `TTL` de la clase silenciosa. |
| `MUU_PUSH_SILENT_MIN_INTERVAL` | `5m` | Espera antes de un `EmailCount`. |
| `MUU_PUSH_SEND_TIMEOUT` | `10s` | Por pedido. |
| `MUU_PUSH_WORKERS` | `8` | Envíos simultáneos. |
| `MUU_PUSH_DEAD_AFTER` | `720h` | Fallo continuo tras el cual se destruye una suscripción. |

Validación al arrancar: push activo con `MUU_SYNC_WATCHER=0` es un aviso en el log (los avisos saldrían con hasta 15 min de demora). Salieron respecto de la v1: `MUU_PUSH_VAPID_SUBJECT`, `MUU_PUSH_VAPID_GRACE` y `MUU_PUSH_MAX_SUBSCRIPTIONS_PER_ACCOUNT`.

**`muu-relay`**

| Variable | Por defecto | Significado |
|---|---|---|
| `RELAY_ADDR` | `:8080` | Escucha. |
| `RELAY_PUBLIC_URL` | — (obligatoria) | Origen público: es el `aud` exigido y el prefijo de los endpoints. |
| `RELAY_SEAL_KEYS_FILE` | — (obligatoria) | Keyring `kid:clave`; la primera sella, todas abren. |
| `RELAY_MAC_KEY_FILE` | — (obligatoria) | Tokens de revocación. |
| `RELAY_ENDPOINT_LIFETIME` | `2160h` | Vida de un endpoint. |
| `RELAY_MAX_BODY` | `2048` | Tope del cuerpo. |
| `RELAY_APNS_TEAM_ID`, `RELAY_APNS_KEYS`, `RELAY_APNS_TOPICS` | — | Equipo, lista de claves (`id:archivo`, separadas por comas; hasta cuatro) y apps de APNs. El relay descubre a qué entorno sirve cada clave. |
| `RELAY_FCM_PROJECT_ID`, `RELAY_FCM_CREDENTIALS_FILE`, `RELAY_FCM_PACKAGES` | — | Proyecto, cuenta de servicio y apps; `…_SECONDARY_…` para rotar. |
| `RELAY_DENY_KEYS_FILE` | vacío | Claves VAPID bloqueadas: clave completa o huella, una por línea. |
| `RELAY_REVOCATIONS_FILE` | — (obligatoria) | Lista de revocación. |
| `RELAY_SUNSET` | vacío | Fecha de retiro anunciada. |
| `RELAY_LIMIT_*` | §10.6 | Límites. |
| `RELAY_TRUSTED_PROXIES` | vacío | Para la IP real detrás del proxy (solo para límites en memoria). |
| `RELAY_METRICS_ADDR`, `RELAY_METRICS_TOKEN_FILE` | — | Métricas en un puerto aparte, nunca expuesto. |

Ninguna clave va en una variable: todas se leen de archivo.

## 15. Métricas y auditoría

**`muud`** (mismo exportador propio, sin dependencias nuevas; etiquetas siempre acotadas):

| Métrica | Etiquetas |
|---|---|
| `muu_push_subscriptions` | `state`, `service` |
| `muu_push_sent_total` | `class`, `service`, `result` (`ok`, `gone`, `rejected`, `auth`, `rate_limited`, `rate_limited_key`, `error`) |
| `muu_push_suppressed_total` | `reason` (una por fila de §7.2) |
| `muu_push_dropped_total` | `reason` (`bad_request`, `too_large`) |
| `muu_push_candidate_errors_total` | — (el savepoint de P-21 se deshizo) |
| `muu_push_latency_seconds` (histograma: candidato → aceptado) | `class` |
| `muu_push_pending` y `muu_push_oldest_pending_seconds` | — |
| `muu_push_origin_breaker_open` | `service` |
| `muu_push_verifications_total` | `result` |
| `muu_push_subscriptions_destroyed_total` | `reason` (`client`, `gone`, `dead`, `vapid_rotated`, `verify_failed`, `expired`, y `session:<razón de M1>`) |
| `muu_push_relay_sunset_timestamp_seconds` | `service` |

Alertas sugeridas: `result="auth"` o `result="rejected"` distinto de cero (la instalación entera puede estar sin avisos); `muu_push_candidate_errors_total` creciendo; `muu_push_oldest_pending_seconds > 600`; interruptor abierto más de 15 min; fecha de retiro presente.

**Auditoría:** `account_audit` recibe `push.subscribe`, `push.verify`, `push.destroy` (con motivo) y `push.vapid.rotate`, con la dirección copiada (C-12), la sesión y el nombre del servicio. Nunca la URL ni las claves.

**`muu-relay`:** `relay_requests_total{result}`, `relay_provider_requests_total{provider,result,reason}`, `relay_provider_latency_seconds{provider}`, `relay_rate_limited_total{scope}`, `relay_registrations_total{platform,result}`, `relay_revocations`, `relay_provider_token_age_seconds{provider}`, `relay_build_info`. Ninguna etiqueta deriva de un pedido.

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
      "properties": ["id","threadId","mailboxIds","receivedAt","from","subject"],
      "urgency": "high" } },
    "emailCount": { "a7f3": { "mailboxId": "b01", "property": "unreadEmails", "urgency": "low" } },
    "muuNotices": { "a7f3": { "kinds": null } }
  } } }, "c1"]] }
```

Respuesta: `{"created":{"s1":{"id":"P41","keys":null,"expires":null,"muu:state":"pending"}}}`. Después: `{"update":{"P41":{"verificationCode":"…"}}}`.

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
POST /v1/registrations  {"platform":"apns","app":"com.example.muu","token":"00fc…","vapidKey":"BA1Hxz…"}
→ 200                   {"endpoint":"https://relay.example.com/p/v1/k2.Qm9…","expiresAt":"2027-03-23T00:00:00Z","revokeToken":"…"}
```

**Un 429 de la clave** (relay → `muud`):

```
HTTP/2 429
Retry-After: 30
Content-Type: application/problem+json

{"type":"about:blank","status":429,"code":"relay.rate_limited_key"}
```

## 17. Códigos de error

**JMAP:**

| Situación | Error |
|---|---|
| `PushSubscription/get` o `/set` desde Basic, una sesión delegada, o una de dispositivo sin el alcance de push | `forbidden` (de método) |
| Pedir `url` o `keys` en `/get` | `forbidden` (RFC 8620 §7.2.1) |
| `url` fuera de la allow-list, sin `https`, con puerto no permitido | `invalidProperties` · `["url"]` |
| `keys` ausente, punto fuera de la curva, `auth` de largo incorrecto | `invalidProperties` · `["keys"]` |
| `types` distinto de `[]` | `invalidProperties` · `["types"]` |
| Código de verificación incorrecto | `invalidProperties` · `["verificationCode"]` |
| Cuenta ajena, filtro o propiedad no soportados (incluida `preview`), urgencia inválida | `invalidProperties` · la ruta exacta (`emailPush/a7f3/properties`), como pide el borrador §5 |
| Intento de cambiar `url` o `keys` | `invalidProperties` |
| Tope de suscripciones | `overQuota` |
| Ritmo de creación | `rateLimit` |

`overQuota` ya existe como `SetError` (`internal/jmap/mail/submission.go:496`, `sieve.go:467`); `rateLimit` (RFC 8620 §5.3) sería nuevo. Los tipos de `SetError` son hoy cadenas dentro de `internal/jmap/mail`; `PushSubscription` no es un método de correo, así que el suyo vive junto al despachador de `internal/jmap`, con los mismos nombres.

**Relay:** tabla de §10.2. **Avisos:** `kind` de §6.5. **Estado de la suscripción:** `muu:state` de §5.2. Regla común (A-M8): los códigos no se renombran ni se reutilizan; lo desconocido se trata como desconocido.

## 18. Slices, criterios de aceptación y tests de mutación

**Orden: que un aviso real llegue a un teléfono real lo antes posible.** Primero el camino más corto (cifrado → relay → APNs → teléfono, empujado a mano), después el servidor, después las reglas. Revisión reforzada en todas: los tests de mutación son obligatorios y se verifican neutralizando la línea sin romper la sintaxis.

| # | Slice | Días | Criterios de aceptación | Test de mutación (debe fallar si…) |
|---|---|---|---|---|
| **0** | Paso previo compartido con M1: el paquete `session` solo con interfaces | 0,5 | `Info` (con `Accounts()` y `HasScope`), `ActiveDevice`, `RevocationHook`, `DeviceRevoked` y `NoticeSink`, con dobles de test, **antes del slice 4**: las dos épicas avanzan en paralelo contra el mismo contrato. Con el gancho nulo y el sumidero nulo todo compila y nada cambia. | — |
| **1** | `internal/webpush` y `muuctl push probe` | 3 | Vectores de RFC 8291 §5 y apéndice A, RFC 8188 §3.1 y RFC 8292 §2.4, byte a byte; todo cuerpo mide 2048; un JSON de 1946 bytes es un error, nunca un truncado; fuzz del descifrador de pruebas. `muuctl push probe -vapid-key-file … -subscription <archivo | ->` cifra un aviso de prueba y lo manda. El endpoint y el secreto `auth` **se leen de un archivo o de la entrada estándar, nunca de banderas**: son la dirección de un dispositivo y quedarían en el historial del shell y en la lista de procesos. | …se reutiliza la sal o la clave efímera; …se omite el delimitador `0x02`; …`exp` supera 24 h. |
| **2** | Relay: núcleo, registro directo, revocación en archivo | 3,5 | Sellar y abrir con rotación de `kid` y AAD; cada fila de §10.2, incluidos los dos 429; el orden de comprobaciones (un pedido inválido nunca llega a la plataforma); registro y revocación sin estado; el registro rechaza un token con forma inválida y un endpoint que pasaría de 2048 bytes; la lista de bloqueo acepta claves y huellas; el tope de silenciosos es por dispositivo en las dos plataformas; tope por token; tope de respuestas de token inválido por origen; el test de arquitectura de imports. | …`k` no se compara con la clave sellada; …`aud` no se compara con el origen propio; …se acepta `exp` a 48 h; …una cápsula vencida, revocada o presentada bajo otro `kid` pasa. |
| **3** | Relay: APNs | 3,5 | Cabeceras y carga por clase contra un servidor HTTP/2 falso; renovación del token a los 50 min y nunca antes de 20; cada razón de error con su traducción; una credencial del relay rechazada da 503, nunca 403; con una clave solo de sandbox y otra solo de producción, cada entorno termina usando la suya y lo recuerda; cada clave usa su propia conexión; un 5xx de Apple da `Retry-After: 900` y una falla sin respuesta, 30. | …`mutable-content` falta en la clase visible; …la clase silenciosa sale con prioridad 10; …`Unregistered` no devuelve 410. |
| **A** | Arnés de app para iOS, con extensión de notificaciones | 2 | App mínima de prueba, nunca publicada: obtiene el token, genera un par de claves, se registra en el relay y muestra el endpoint y las claves para pegarlos en `muuctl push probe`; su extensión descifra y muestra remitente y asunto. Necesita la cuenta de desarrollador y una clave de APNs del publicador. Usa un **identificador de paquete provisorio** (`RELAY_APNS_TOPICS` es configuración): no depende del dominio ni de D-S1. Es código de M11 adelantado; lo hace quien vaya a hacer M11. | — |
| | **Hito 1 (día ≈ 10 si el arnés se hace en paralelo; ≈ 12 con una sola persona): aviso real en un iPhone real**, empujado con `muuctl push probe` contra un arnés mínimo de app. **Lo primero que se mide** es la medición 0 de §19 (si la alerta de relleno despierta a la extensión); después, las 2 y 4. | | | |
| **4** | `netguard`, esquema, `PushSubscription`, VAPID, verificación | 5 | Los tests del proxy de imágenes pasan sin cambios; el push rechaza `http`, puertos fuera de la entrada, redirecciones y cada rango vetado. Cada fila de §17; `url` y `keys` nunca salen en `/get`; `types` distinto de `[]` se rechaza; `expires` nunca lo fija el servidor; ningún pedido a la URL antes de verificar, salvo el de verificación; 5 intentos fallidos destruyen; `pending` se borra a los 15 min; rotar VAPID destruye todo y cambia `sessionState`; `/get` solo devuelve las de la misma sesión; las capabilities no se anuncian sin el alcance. | …se quita el veto de la dirección marcada; …se envía a una suscripción `pending`; …la comparación del código no usa `subtle`; …falta el chequeo del alcance o del tipo de sesión (Basic logra suscribirse). |
| **5a** | Candidatos: lo mínimo | 2 | Candidato solo con `PhaseIncremental` y primera aparición del `raw_sha256`; S-1 a S-5; sincronización inicial de 10.000 mensajes: **cero** candidatos; mover un correo viejo a Recibidos: cero; `fileinto :copy` con la carpeta ajena sincronizada primero: **exactamente un** aviso; un pospuesto cuya fila de origen ya se borró no sale como entrega; con las tablas de push rotas, el sync sigue y la métrica sube (P-21). | …`PhaseBackfill` genera candidatos; …se quita la condición de primera aparición; …el error del savepoint aborta el lote. |
| **6a** | Emisor: camino feliz | 2 | Arma, cifra y envía; 2xx borra lo pendiente y anota lo avisado; 404 y 410 destruyen; la URL no aparece en ningún log (test que captura la salida); `ActiveDevice` en cada envío. | …un 410 no destruye; …se envía con la sesión cerrada. |
| | **Hito 2 (día ≈ 21 con una persona; ≈ 12 con dos, una en el relay y otra en `muud`): un correo real produce un aviso real.** Hasta que M1 esté integrada, con una sesión inyectada por una costura de test que no existe en el binario publicado. | | | |
| **7** | Relay: FCM, y arnés de Android | 2,5 + 1 | Mensaje solo `data`; prioridad por clase; una sola `collapse_key`; traducción de errores; token de acceso con la biblioteca estándar. El arnés de Android (1 día, identificador provisorio) hace lo mismo que el de iOS con un servicio de FCM. | …aparece un bloque `notification`; …`UNREGISTERED` no devuelve 410. |
| **5b** | Candidatos: el resto de §7.2 | 3 | Un test por fila S-6 a S-15, con ese nombre; S-7 con sus tres condiciones (un correo ajeno con un Message-ID de la víctima **sí** avisa); dos pasadas simultáneas con el mismo contenido: un solo aviso. | …se evalúa antes del silencio; …se quita la segunda consulta de silencio con el MOVE fallando; …se quita el filtro de rol; …S-7 mira solo el Message-ID. |
| **6b** | Emisor: fallas | 3,5 | Cada fila de §8.3 con un servicio falso; un 429 de un endpoint **no demora a otra suscripción** del mismo origen, y uno con `relay.rate_limited_key` sí pausa el origen; `relay.key_mismatch` destruye solo esa suscripción y no mueve el interruptor; cinco verificaciones rechazadas seguidas no pausan el origen; los demás 401 y 403 se reintentan una vez con un JWT nuevo, no descartan nada y recién entonces cuentan; un reloj atrasado 2 h sigue entregando; el emisor no tiene ninguna transacción abierta durante el POST (el gancho termina en milisegundos con un envío en vuelo); `suspended` vuelve sola a `active` y se ve en `muu:state`; relay falso caído 2 h: al volver, un resumen por cuenta, cero duplicados, cero pérdidas; reinicio a mitad de envío: a lo sumo un duplicado con el mismo `muu:seq`; la política `none` se aplica a lo ya encolado. | `TestSilentRateLimitDoesNotDelayVisible` (un 429 a un silencioso mueve `next_visible_at`); …un 429 común pausa el origen; …un 503 con `Retry-After` cuenta para el interruptor; …un 403 descarta el aviso; …`relay.key_mismatch` o un envío de verificación cuentan para el interruptor; …el emisor mantiene el bloqueo de fila durante el POST; …se sigue una redirección; …`none` deja pasar `subject`. |
| **8** | Contador y foto vigente | 2,5 | `EmailCount` solo si cambió; `updated` estrictamente creciente; leer en otro cliente saca el `id` de `muu:live`; tope de 40 con `muu:liveTruncated`; el consumidor interno no altera `Subscribers` (P-17). | …el consumidor del broker cuenta como SSE (con push activo, la cuarta pestaña debe seguir aceptada y la quinta rechazada). |
| **9** | Avisos `MuuNotice` y cierre de sesión | 2,5 | `mail.returned` una sola vez; `send.failed`; `device.added` llega a las otras sesiones y no a la nueva; C-6 completo: el gancho no envía y tarda milisegundos, el aviso final sale solo en los casos del punto 2, la suscripción muere a los 5 s como máximo; el aviso final sale con la cuenta ya borrada y con el presupuesto agotado, sin `accountId`; `NoticeSink` se llama después del commit y su error no afecta al ingreso. | `TestOnlyRevocationNoticeBypassesLiveSessionCheck`; `TestRevocationHookDestroysSubscriptions`; …`user_signed_out` produce aviso; …el despertado también sale como `EmailPush`. |
| **10** | Operación de `muud` | 2 | Métricas y auditoría de §15; línea de arranque con los hosts autorizados; `muuctl push status`, `vapid show`, `vapid rotate` (con confirmación) y `test <cuenta>`; `deploy/README.md` y `SECURITY.md`. | …destruir por sesión cerrada no audita. |
| **11** | Operación del relay | 2,5 | Métricas; imagen sin privilegios; compose de ejemplo con su proxy; runbook de rotación de claves; `Sunset`; **test que recorre toda la salida del relay y de su proxy bajo carga y no encuentra ni una IP ni una ruta de cápsula** (condición de D-P4). | …el proxy de ejemplo registra la ruta. |
| **G** | Gate | 4 | §19 completo en dispositivos reales, con la app de M11 o el arnés; segunda pasada de auditoría. | — |

**Totales.** Paso previo compartido = 0,5. M2 (slices 1, 4, 5, 6, 8, 9, 10) = **25,5 días** (el 6b sube a 3,5 por el arriendo y las reglas del 403). M3 (2, 3, 7, 11) = **12 días**. Arneses de app = **3 días** (adelanto de M11). Gate = 4. **Total = 45 días** de una persona; con dos en paralelo, unas 5 semanas de calendario.
Contra la v1: se fueron unos 6 días de recortes (prueba de posesión, `StateChange`, transición VAPID, `@webpush`, PostgreSQL en el relay) y entraron unos 3 de correcciones. M3 vuelve a la talla M del plan. La v1 decía "M2 = 3-4 semanas", pero sus propias tallas sumaban más; este número es el honesto.

## 19. Qué hay que medir en dispositivos reales (P7)

| # | Medición | Por qué no alcanza el simulador |
|---|---|---|
| **0** | **Si una alerta que solo trae `title-loc-key` y `loc-key` despierta a la extensión de iOS.** Apple dice que la carga debe incluir "an alert dictionary with title, subtitle, or body information"; no dice si las claves de localización cuentan. Es lo primero que se mide en el Hito 1. **Plan B, ya decidido:** el relay manda `title` y `body` literales (el nombre de la app y un texto neutro, configurables por app en el relay), y la extensión los reemplaza; se pierde solo el idioma del relleno, que es lo que se ve cuando la extensión falla. | Sin esto no hay contenido en ningún aviso de iOS. |
| 1 | Latencia entrega SMTP → aviso visible, p50 y p95, iOS y Android, Wi-Fi y datos, pantalla apagada. | Es la meta del hito. |
| 2 | La extensión de iOS descifra 2048 bytes y prueba hasta 16 claves dentro de su tiempo y memoria. | Límites que el plan no pudo verificar. **Se puede medir en el Hito 1.** |
| 3 | *(solo si algún día se agrega la prueba de posesión, §10.3)* Un push silencioso llega con la app en primer plano, en iOS, de forma fiable. | Apple no garantiza la entrega de pushes de fondo. |
| 4 | Qué muestra iOS cuando la extensión no puede descifrar o se queda sin tiempo. | Es el relleno. **Hito 1.** |
| 5 | Descarte al leer en otro lado: tasa real en iOS con la app en segundo plano, suspendida y cerrada a la fuerza. | §7.4 lo declara de mejor esfuerzo; hay que saber cuánto. |
| 6 | Insignia: corrección tras un aviso visible y al abrir. | Idem. |
| 7 | Android: `HIGH` despierta en Doze; que la instalación no sea degradada tras 7 días de uso real. | FCM degrada por comportamiento observado. |
| 8 | Tras 3 días sin conexión: cuántos avisos llegan en cada plataforma y si `muu:seq` dispara la sincronización. | Depende de APNs y FCM. |
| 9 | Rotación del token de dispositivo: la app se registra de nuevo y recrea la suscripción sin perder avisos. | Solo ocurre en dispositivos. |
| 10 | UnifiedPush con un distribuidor real, sin Google. | Ruta sin relay. |
| 11 | Dos cuentas de dos servidores Muu distintos en un mismo teléfono. | Prueba de claves y A-M7. |
| 12 | **Pantalla bloqueada:** se ven remitente y asunto, nunca texto del cuerpo, tampoco al mantener apretado; con contenido oculto, solo la cantidad. En iOS y en Android. | Es la decisión de §6.8; depende del sistema. |

## 20. Decisiones que necesitan a los mantenedores

> **Respondidas el 2026-12-23, con la recomendación de cada una:** D-P1 (encendidas, con interruptor), D-P2 (puede atrasarse; nadie más ve el número) y D-P3 (12 meses de aviso previo si se cierra, sin porcentaje de disponibilidad). **Pendiente:** D-P4, que se firma recién con la prueba de R5, y el número del tope de uso.

**Ya decidido (2026-12-23), y reflejado en §6.8:** qué se ve con el teléfono bloqueado, y que la carpeta se llama Recibidos.

Las cuatro, con la recomendación que se les presentó:

**D-P1 — ¿Las notificaciones vienen encendidas en una instalación nueva de Muu?**
Encendidas significa que el servidor de quien instala Muu queda autorizado a hablar con el relay del publicador. No manda nada hasta que un usuario instala la app y activa los avisos; a partir de ahí, el relay ve la dirección de ese servidor y los horarios de sus avisos, nunca el correo.
*Recomendación: encendidas, con un interruptor de una línea, un párrafo claro en la guía de instalación y una línea en el arranque del servidor que diga a qué host queda autorizado a conectarse.* Si vienen apagadas, la mayoría instalará la app y no recibirá avisos sin entender por qué.

**D-P2 — En iPhone, ¿el número rojo del ícono puede atrasarse a cambio de que nadie más lo vea?**
Para que baje al instante cuando alguien lee un correo en la computadora, el relay y Apple tendrían que ver cuántos correos sin leer tiene cada persona. Si no lo ven, el número se corrige con el siguiente aviso o al abrir la app.
*Recomendación: que nadie lo vea.*

**D-P3 — ¿Qué promete el publicador sobre el relay gratuito?**
*Recomendación:* (a) **prometer un plazo de aviso** antes de cerrarlo o de dejar de ofrecerlo gratis: doce meses; (b) **publicar el tope de uso por servidor como política de uso**, ampliable a pedido; (c) **no prometer un porcentaje de disponibilidad**: queda como meta interna. Un servicio gratuito de un equipo chico no debería firmar un nivel de servicio. Falta que digan el número de meses y el tope.

**D-P4 — ¿Se firma la declaración de privacidad del relay (§10.9), y con qué número?**
*Recomendación:* firmarla **solo cuando exista la prueba** de que ni el relay ni su proxy escriben direcciones ni rutas (slice 11), con revisión legal, y con un número concreto de días para lo único que sí se anota (el identificador de la clave de un servidor que abusa): **siete días**. Antes de esa prueba, es una promesa que nadie comprobó.

Además, sin ser una decisión de esta spec: **el nombre de host del relay queda grabado en cada release**, igual que el dominio de la app. Conviene decidirlos juntos (D-S1 de `L2-device-sessions.md`).

## 21. Autoataque: lo que se encontró y lo que queda débil

**Corregido** (en la v1 por el autor; lo marcado *v2* salió de la auditoría):

| Ataque | Corrección |
|---|---|
| El despachador de push le quita una conexión SSE a cada cuenta. | P-17. |
| El silencio archiva con un MOVE que puede fallar; el aviso saldría igual. | S-6. |
| Despertar un pospuesto avisa dos veces. | P-18 (*v2*: antes era una regla aparte por Message-ID). |
| El usuario quita la cuenta sin conexión y recibe relleno para siempre. | Revocación en el relay y vencimiento (§10.4). |
| La cola guarda asuntos en reposo. | P-3. |
| Un `Topic` por hilo filtra estructura y rompe FCM. | P-8. |
| Un aviso podría ordenar el borrado del teléfono. | `session.revoked` es un indicio. |
| El tamaño del cuerpo filtra el largo del asunto. | P-2. |
| Tras una caída del relay, todas las suscripciones reintentan a la vez. | Interruptor por origen. |
| Un JWT emitido para el relay se reutiliza contra otro servicio. | `aud` exacto. |
| La cápsula queda en los logs de acceso. | Prohibido registrar la ruta, con test, también en el proxy (*v2*). |
| *v2* — Un usuario con una lista ruidosa frena los avisos de toda la instalación. | P-20; límites de `muud` por debajo de los del relay. |
| *v2* — Una suscripción `suspended` no vuelve nunca y nadie se entera. | §8.3: 401 y 403 no descartan; `suspended` reintenta; `muu:state`; alertas. |
| *v2* — El aviso final de sesión cerrada era imposible de enviar con las propias reglas. | C-6: `closing` y una única excepción, con test de mutación. |
| *v2* — Quien conoce un Message-ID suprime un aviso. | P-14 y P-18. |
| *v2* — Un correo movido a Recibidos avisa como nuevo. | P-18. |
| *v2* — Un operador se hace pasar por otro servidor si la app reutiliza claves; el relay repite avisos viejos. | §6.9, puntos 1 y 3. |
| *v2* — Un error de push aborta un lote de correo. | P-21. |
| *v2.1* — Una entrega con copia a otra carpeta llega a Recibidos sin aviso si esa otra carpeta se sincroniza primero. | Ventana de 2 minutos en P-18 (§7.1). |
| *v2.1* — Cinco suscripciones con una cápsula de otra clave pausan los avisos de toda la instalación. | `relay.key_mismatch` es de la suscripción; las verificaciones no mueven el interruptor (§8.3). |
| *v2.1* — El gancho de sesión cerrada espera al emisor más de lo que M1 le da. | Arriendo en vez de bloqueo de fila (§8.1). |
| *v2.1* — El aviso final no puede salir al borrar una cuenta ni con el presupuesto agotado. | Excepción también a S-13 y S-15; sin `accountId`. |
| *v2.1* — Un error de las tablas de push aborta un ingreso. | `NoticeSink` después del commit, de mejor esfuerzo (C-10). |
| *v2.1* — Tokens inventados empujados contra Apple y Google. | Formato validado al registrar y tope por origen (§10.6). |

**Lo que queda débil, sin maquillaje:**

1. **La privacidad frente al relay es de confianza.** Ve la IP del operador (y por DNS inverso su host), cuántos dispositivos tiene y cuándo recibe correo cada uno. Solo lo acotan D-P4, un relay propio o UnifiedPush.
2. **iOS: descarte e insignia son de mejor esfuerzo**, y no hay forma de ocultar un aviso que no se pudo descifrar.
3. **Relleno como molestia, ahora con una puerta más.** Sin prueba de posesión, quien tenga el token de dispositivo de otro puede mostrarle "Correo nuevo" dentro de los topes de §10.3, igual que un operador malicioso con sus ex-usuarios.
4. **La seguridad depende de la app** (§6.9): claves por suscripción y descarte de repeticiones no los puede imponer el servidor.
5. **Un solo proveedor y, en la primera versión, una sola instancia del relay.** Si cae, no hay avisos nuevos para nadie hasta que vuelva; no se pierde nada, pero se atrasa.
6. **Rotar la clave VAPID corta los avisos de todos** hasta que cada persona abra la app.
7. **Quien no abre la app en 90 días deja de recibir avisos** (§6.9, punto 6).
8. **El borrador -06 puede cambiar**, y nos apartamos de él en seis puntos (§6.6).
9. **La API de FCM se está moviendo** (§23).
10. **Los umbrales de "atrasado" (10 min, 24 h, 20 mensajes) son criterio**, no medición.
11. **La insignia cuenta un solo buzón por cuenta.**
12. **Con la política `none`, y con el contenido oculto, el aviso es solo un número** hasta que exista el token de lectura de C-9.
13. **`muud` es de una sola instancia.**

## 22. Contradicciones entre documentos y código

Vale el código. Ninguna se corrige aquí.

| Documento | Dice | El código hace |
|---|---|---|
| `L2-sync-engine.md` §2.5 | "Cuentas sin sesión activa: watcher se apaga tras N min." | No existe: hay un watcher por cuenta siempre. **El push depende de eso**; queda como invariante. |
| `L2-sync-engine.md` §2.5 | Reconciler "default 6 h". | 15 minutos (`internal/sync/watcher.go:107-135`). |
| `L2-jmap-write.md` W-A4 | "heartbeat (comentario SSE) cada 30 s". | Un evento `ping` con datos, con intervalo pedido por el cliente y desactivable (`eventsource.go:557-600`). |
| `L2-jmap-write.md` W-A4 | "`Last-Event-ID` para resume". | El id es la foto del estado; no hay historial (`eventsource.go:36-58`). |
| `internal/sync/pipeline.go:85-90` (comentario) | "InsertMessages has no ON CONFLICT clause." | Sí la tiene (`internal/store/messages.go:38-50`). |
| `L3-mobile-app-plan.md` M3 | El relay "guarda solo `id opaco → token…`". | Esta spec no guarda nada (P-1). |
| `L3-mobile-app-plan.md` M2 | "tope por cuenta". | Tope por sesión, y por cuenta derivado del tope de dispositivos de M1. |
| `L3-mobile-app-plan.md` M2 | "`EmailPush`/`EmailCount`" del borrador para todo aviso. | El borrador excluye lo creado por APPEND; por eso existe `MuuNotice`. |
| `L3-mobile-app-plan.md` M2 | VAPID, sin más. | En la primera versión rotar la clave destruye las suscripciones. |
| `L3-mobile-app-plan.md` M11 | La extensión de iOS, "si hace falta, lo pide directo al Muu dentro de los 30 s". | No en la primera versión (C-9). |
| Perfil OAuth de correo §10.3.1 | `webpush-vapid` va con el alcance `mail`. | Va con el alcance de push (§5.1). |
| RFC 8620 §7.2 | `types: null` = todos los tipos; `keys` opcional. | `types` debe ser `[]`; `keys` obligatorio. |
| Canon 08, síntesis 17 | "the badge counts unread mail in notified folders". | Un buzón por cuenta. |

## 23. No verificado (no funda decisiones)

- **Que una alerta con solo `title-loc-key` y `loc-key` haga correr la extensión de iOS** (medición 0 de §19; plan B decidido).
- Los límites de memoria de la extensión de notificaciones (Apple no los publica).
- **La especificación de servidor de UnifiedPush**: la página no se pudo abrir; la v1 citaba de ella "no seguir redirecciones" a partir de un extracto de buscador. La regla se funda ahora en RFC 8620 §8.6. La especificación de Android (AND_3.1.0) sí se leyó.
- El alcance real de la obsolescencia de `token` frente a `fid` y de `android_v2` en FCM.
- Cómo cuenta FCM los 4096 bytes de `data`; se dejó margen.
- Los hosts de los servicios Web Push de Chrome, Firefox y Edge (solo importa para §11).
- Qué hace Gmail con el aviso de un correo que uno se manda a sí mismo, y qué cuenta la insignia de iOS.
- El comportamiento del token de dispositivo y de las claves de APNs tras traspasar una app a otro equipo.
- Que el sistema, en iOS y en Android, permita cumplir §6.8 exactamente como está escrito (medición 12).
- Los números de capacidad de §10.7: son cuentas, no mediciones.

## 24. Fuentes (recuperadas el 2026-12-23)

- RFC 8620 §7.1, §7.2, §8.6-8.8 — `rfc-editor.org/rfc/rfc8620`
- RFC 8030 §5, §7.2, §7.3, §8 — `rfc-editor.org/rfc/rfc8030`
- RFC 8291 §2-4, §7, apéndice A; RFC 8188 — `rfc-editor.org/rfc/rfc8291`
- RFC 8292 §2-5 — `rfc-editor.org/rfc/rfc8292`
- RFC 9749 (marzo de 2025) §3-6 — `rfc-editor.org/rfc/rfc9749`
- `draft-ietf-jmap-emailpush-06` (2026-12-08; documento del grupo de trabajo JMAP; vence el 2027-06-11) — `datatracker.ietf.org/doc/draft-ietf-jmap-emailpush/`
- Go: notas de la versión 1.24 (`crypto/hkdf`) y 1.27 — `go.dev/doc/go1.24`, `go.dev/doc/go1.27`
- Apple: *Sending notification requests to APNs*, *Handling notification responses from APNs*, *Establishing a token-based connection to APNs*, *Generating a remote notification*, *Modifying content in newly delivered notifications*, *Pushing background updates to your app*, *Sending web push notifications in web apps and browsers* — `developer.apple.com/documentation/usernotifications`
- Firebase: referencia REST v1 (`projects.messages`, `messages:send`, `ErrorCode`), *Set and manage Android message priority*, *Throttling and quotas*, *Scale FCM*, *Understanding message delivery* — `firebase.google.com/docs`
- UnifiedPush: especificación de Android AND_3.1.0 — `unifiedpush.org/developers/spec/android/`

## 25. Aprobación

- [x] Auditoría independiente de la v1 (2026-12-23): apta con correcciones; incorporadas en esta v2.
- [x] Qué se ve con el teléfono bloqueado y el nombre "Recibidos": decidido por los mantenedores el 2026-12-23.
- [x] Contrato de §12 conciliado con `L2-device-sessions.md` §7 y §5.11.
- [x] Segunda pasada de auditoría (2026-12-23): seis correcciones de redacción, incorporadas en la v2.1 (§26).
- [ ] Comprobación de esas seis correcciones (no hace falta una tercera pasada completa).
- [ ] D-P1…D-P4 respondidas por los mantenedores.

## 26. Qué cambió de la v1 a la v2

| Tema | Cambio | Dónde |
|---|---|---|
| Un 429 frenaba a toda la instalación | Por suscripción; `relay.rate_limited_key` para el tope de la clave; límites de `muud` por debajo de los del relay; silencioso cada 5 min | P-20, §8.3, §9.3, §10.2 |
| `suspended` sin salida | 401 y 403 son fallas del origen y no descartan; `suspended` reintenta sola; `muu:state`; alertas | §5.2, §8.3, §15 |
| Aviso final de sesión cerrada | El gancho marca `closing` y encola; única excepción a S-14 y C-7 | §12 C-6 |
| Supresión por Message-ID | S-7 con tres condiciones; deduplicación por contenido | P-14, P-18, §7.2 |
| Obligaciones de la app | Sección nueva | §6.9 |
| Correo movido o copiado a Recibidos | Solo avisa la primera aparición del contenido | P-18, §7.1 |
| `expires` | El servidor no lo fija | §5.2 |
| Desviaciones del borrador | Tabla explícita | §6.6 |
| Citas | `sub` es "MAY include"; la regla de redirecciones se funda en RFC 8620 §8.6; RFC 9749 §6 habla del 403 | P-13, §9.2, §5.3 |
| Acople entre sync y push | Savepoint; el sync no depende del push | P-21, §8.1 |
| `PushVerification` visible; 90 días sin abrir | Declarados como obligación y como límite | §5.3, §6.9 |
| Tope por cuenta | Derivado del tope de dispositivos de M1 | §9.3 |
| FCM colapsables; AAD de la cápsula | Anotados | §7.4, §10.1, §10.5 |
| Contrato con M1 | Reescrito: alcance y tabla método → alcance, `Info.Accounts()`, razones de M1, `closing`, `device.added`, C-8 y C-9 diferidos | §5.1, §12 |
| Aviso `device.added` | Nuevo | §6.5, §12 C-10 |
| Recortes | Prueba de posesión, `StateChange` por push, transición VAPID, `@webpush`, PostgreSQL en el relay: fuera, cada uno con su camino de regreso | §1, §5.2, §5.4, §10.3, §10.4, §11 |
| Pantalla bloqueada | Remitente y asunto; nunca texto; `preview` eliminado; con contenido oculto, solo la cantidad | P-19, §6.8 |
| D-P3 y D-P4 | Sin porcentaje de disponibilidad; la declaración se firma tras la prueba y con un número | §10.7, §10.9, §20 |
| Slices | Reordenados hacia el primer aviso real; tallas en días | §18 |

### De la v2 a la v2.1 (segunda pasada)

| Tema | Cambio | Dónde |
|---|---|---|
| "Primera aparición" dejaba sin aviso una entrega con copia | Ventana de 2 minutos; cuentan las filas borradas; todas las copias simultáneas son candidatas | P-18, §7.1, S-8, slice 5a |
| Todo 403 era falla del origen | `relay.key_mismatch` destruye solo esa suscripción; los demás se reintentan una vez con un JWT nuevo; las verificaciones nunca cuentan para el interruptor | §8.3, slice 6b |
| Bloqueo de fila durante el POST | Arriendo (`lease_until`) | §8.1, §13 |
| Aviso final contra S-13 y S-15 | Excepción a las tres reglas; sin `accountId` | §6.5, §7.2, §12 C-6 |
| `device.added` | `session.NoticeSink`, después del commit, de mejor esfuerzo | §12 C-10 |
| Tolerancia de reloj | Casi 12 h hacia adelante; 1 h hacia atrás antes de necesitar el reintento | §5.4 |
| Razones de M1 | Se agrega `app_password_revoked`; lo no listado se registra como `unknown` | §12 C-6 |
| Migraciones | Push empieza en `0019` | §12 C-11, §13 |
| Tokens basura en el registro abierto | Formato validado; tope de respuestas de token inválido por origen; tope de verificaciones fallidas en `muud`. **No** se bloquea sola la clave, con su razón | §9.3, §10.3, §10.6 |
| Orden de construcción | Paso previo compartido con las interfaces de `session`; arneses de app presupuestados, con identificador provisorio | §18 |

### De la v2.1 a la v2.2 (lo que mostró construir los slices 0 a 3)

| Tema | Cambio | Dónde |
|---|---|---|
| Un 429 a un silencioso demoraba los avisos visibles | Las esperas se guardan por clase (`next_visible_at`, `next_silent_at`); `TestSilentRateLimitDoesNotDelayVisible` | §8.3, §13, slice 6b |
| Claves de APNs restringidas a un entorno | El relay prueba las claves configuradas y recuerda cuál sirve en cada entorno; acepta una lista | §10.5, §14 |
| Apple ata la conexión a su primera clave | Una conexión por clave y por entorno | §10.5 |
| 15 minutos antes de reintentar un 5xx | Se respeta el texto de Apple para respuestas 5xx (`Retry-After: 900`); 30 s solo para fallas sin respuesta; un 503 con `Retry-After` no mueve el interruptor de `muud` | §8.3, §10.5 |
| Lista de bloqueo | Acepta huellas | §10.6, §14 |
| Tope de silenciosos | Por dispositivo, también hacia FCM | §9.3, §10.6 |
| Endpoints de más de 2048 bytes | Rechazados en el registro | §10.1 |
| Un aviso por app con el teléfono sin conexión | Verificado en el texto de Apple; sale de §23 | §7.4, §8.4 |
| Tamaño del token de APNs | Sin mínimo ni máximo propios | §10.6 |
| La alerta de relleno y la extensión | Sin verificar: primera medición del Hito 1, con plan B decidido | §18, §19, §23 |
| `muuctl push probe` | Solo archivo o entrada estándar | §18 |
