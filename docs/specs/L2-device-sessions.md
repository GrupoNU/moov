# Spec L2 — Sesiones de dispositivo, ingreso de la app nativa y descubrimiento (épica M1)

> **Estado:** v2.1, **aprobada para construir** (2026-12-23), tras una auditoría independiente en dos pasadas cuyas correcciones están incorporadas (registro de cambios al final).
> **Autor:** mantenedores de Muu · **Nivel:** L2, revisión reforzada (plan móvil §4)
> **Base:** [plan móvil L3](L3-mobile-app-plan.md) §2, §3 (A-M2, A-M7…A-M10), M1/M2/M5, §7 · [ADR-001](../adr/ADR-001-arquitectura.md) §4-§5 · [ciclo de credenciales](L2-credential-lifecycle.md) §7 · [contrato de sesiones delegadas](L2-accounts-api-contract.md) §3 · [push](L2-push.md) §12 · el código de `internal/jmaphttp`, `internal/store`, `internal/crypto`, `internal/mailcow`, `web/src/auth` y `deploy/Caddyfile`.
> **Solo especificación.** Las decisiones que necesitan a los mantenedores están en §12; lo demás está decidido acá, con su razón y la opción descartada (§4).
> **Hito de cierre:** un teléfono real agrega una cuenta escribiendo dirección y contraseña en la página de ingreso de su Muu, queda adentro con una sesión atada al chip, sobrevive a un refresco con la respuesta perdida, y deja de funcionar en el siguiente contacto después de cerrarlo desde "Tus dispositivos".

---

## 1. Objetivo y no-alcance

**Objetivo.** Que `muud` sea, en cada host que atiende, un servidor de autorización OAuth para clientes nativos según el perfil `draft-ietf-mailmaint-oauth-public` (con una desviación declarada, §2.2-9), y que la sesión resultante sea una fila de una tabla única (`kind = delegated | device`, con lugar para `browser`), revocable, con alcances explícitos, atada a una clave del hardware del teléfono (DPoP) y a un host. Más: página "Tus dispositivos", avisos de nuevo dispositivo, señal de borrado remoto, descubrimiento del Muu de un dominio y, como última rebanada independiente, emparejamiento por QR.

**No-alcance.**
- El push (M2/M3, [L2-push](L2-push.md)). Acá solo se fija lo que M2 necesita de M1 (§7).
- La app (M4-M5). Acá se fijan las obligaciones del cliente que el servidor no puede hacer cumplir (§5.20).
- El cambio del ingreso de la web a sesión de servidor (fase C). M1 **no la prepara**: solo evita bloquearla (el valor `browser` existe en el enum y la página de ingreso no supone que el cliente sea una app). Sí se corrige, aparte, un problema que el ingreso Basic de la web tiene **hoy** (§5.21).
- Federación con el OAuth2 de Mailcow (fase B), 2FA y passkeys propios.
- App Attest / Play Integrity (plan §5).
- Compartir buzones. A-M7 se cumple en el **cable**; el interior no se refactoriza (§5.12).
- Un modo sin DPoP, una tabla de clientes, servir PACC, `print-dns -check`: recortados (§4).

## 2. Lo que el código hace hoy

### 2.1 Hechos

| # | Hecho | Dónde |
|---|---|---|
| H1 | Hay tres formas de autenticar una ruta de casilla: Basic (contraseña validada por IMAP LOGIN real), `Bearer mds1_…` (sesión delegada) y un token corto en la query para SSE y descargas. El esquema del header elige el camino. | `internal/jmaphttp/middleware.go:28-47`, `auth.go:203-267`, `delegated.go:507-554`, `token.go:399-426` |
| H2 | Con Basic, **la contraseña viaja en cada request**. El servidor la valida contra Dovecot y recuerda el resultado positivo 10 min como HMAC bajo una clave aleatoria por proceso. | `auth.go:215,246,265`, `authcache.go:14-44`, `auth.go:127` |
| H3 | La PWA guarda usuario y contraseña en `sessionStorage`. | `web/src/auth/session.ts:64,74-78` |
| H4 | Todo el I/O de correo (sync, escrituras IMAP, SMTP, Sieve) usa la **app password sellada** de la cuenta, nunca la contraseña que tipea el usuario. | `cmd/muud/sync.go:500`, `internal/provision/mint.go:176`, `internal/crypto/crypto.go:380` |
| H5 | El camino Bearer no toca Dovecot: resuelve el hash del token en la tabla y consulta el estado de la cuenta en el store **en cada request**. | `delegated.go:471-489,534-553`, `auth.go:318-328` |
| H6 | La sesión delegada es opaca, se guarda su SHA-256, expira a las 12 h deslizantes con techo de 7 días. Renovar **crea una fila nueva** y acorta la vieja a 60 s. | `delegated.go:99-117,299-314,787-800`, `internal/store/migrations/0013_delegated_sessions.sql:32-55` |
| H7 | La fila de sesión no guarda host, alcances, cliente ni dispositivo. Tiene `issuer NOT NULL` y FK a la cuenta con `ON DELETE CASCADE`. | `0013_delegated_sessions.sql:37-41`, `internal/store/delegated.go:21-33` |
| H8 | "Un dominio, una puerta": el vínculo dominio→host se aplica **después** de probar la credencial, en cada request. | `hostbinding.go:53-69`, `middleware.go:42`, `delegated.go:744,776` |
| H9 | Suspender o borrar una cuenta, y el diagnóstico `revoked` de su credencial, llaman a un único punto que revoca sesiones delegadas, tokens cortos y la caché de credenciales, juntando los errores y siguiendo. | `cmd/muud/accounts.go:338-368`, `internal/credcheck/diagnose.go:411-415` |
| H10 | Los tokens cortos (push/blob) viven en memoria y se revocan **por cuenta**, no por sesión. | `token.go:201,301` |
| H11 | Un stream SSE abierto no se cierra por revocación ni por suspensión: no hay código que lo haga. | `eventsource.go` (búsqueda de `revoke`/`suspend` sin resultados; handler en `:156`) |
| H12 | Límites: bloqueo exponencial por IP+cuenta; **presupuesto global de 20 fallos cada 10 min** hacia Dovecot; 30 canjes/min y 60 rechazos de bearer/min por IP. | `auth.go:78-90,127-131`, `lockout.go:8-27`, `delegated.go:122-129`, `clientip.go:92-121` |
| H13 | Una casilla que Muu no atiende recibe el rechazo de contraseña incorrecta **sin LOGIN**, con golpe de bloqueo, pero **sin descontar del presupuesto global** (solo un rechazo real de Dovecot lo descuenta). | `auth.go:225-239`, `auth.go:371-373` |
| H14 | La URL base del objeto de sesión JMAP: si hay URL configurada y el host del request **no** está declarado por una marca, se devuelve la configurada tal cual; si está declarado, la configurada con el host del request; sin configurar, sale de `Host` y de `X-Forwarded-Proto`, que se lee sin comprobar quién lo manda. | `session.go:484-503` |
| H15 | El objeto de sesión JMAP anuncia una cuenta. La pertenencia del `accountId` se valida **en cada handler** (12 sitios comparan contra `caller.JMAPAccountID()`), no en el dispatcher. | `session.go:150-162`; `grep JMAPAccountID internal/` |
| H16 | El borde solo manda a `muud` las rutas listadas y solo atiende los nombres de `MUU_DOMAINS`. El service worker y el proxy de desarrollo tienen cada uno su lista de prefijos. El service worker toma el control al instalarse. | `deploy/Caddyfile:66,136`, `web/public/sw.js:88-112,144,160`, `web/vite.config.ts:59` |
| H17 | La CSP del shell fija `form-action 'self'`. El log de acceso tapa los parámetros de query que son capacidades. | `deploy/Caddyfile:199,237-250` |
| H18 | El middleware CORS envuelve **todas** las rutas. | `routes.go:241,264`, `cors.go:61-77` |
| H19 | El cliente de Mailcow no lee `attributes.passwd_update`. **Sí** decodifica el hash de cada app password y lo guarda fuera de todo campo exportado; bcrypt ya está en el árbol de vendor. | `internal/mailcow/client.go:193-222,338-373,460`; `vendor/golang.org/x/crypto/bcrypt` |
| H20 | `Keyring.Derive(label)` da claves que sobreviven a un reinicio y cambian al rotar la clave primaria. | `internal/crypto/crypto.go:164` |
| H21 | La tabla de auditoría de la API de cuentas tiene columnas genéricas y `address NOT NULL`. | `0012_service_accounts_and_accounts_api.sql:128-139` |

**¿Una sesión de dispositivo necesita la contraseña del usuario después del ingreso?** No (H4, H5). La contraseña se usa una vez, en la página de ingreso; después la sesión vive de su fila y el correo se mueve con la credencial sellada. Eso es justamente lo que obliga a §5.19: la sesión hereda **todo** el poder de la credencial de Muu, sea cual sea el secreto con que se entró.

### 2.2 Documentos que no coinciden con el código o entre sí

1. **L2-jmap-server §2.2** dice caché con argon2id; el código usa HMAC-SHA256 (`authcache.go:20-39`). Vale el código.
2. **Ciclo de credenciales §7** exige que "no aprovisionada" y "contraseña incorrecta" sean indistinguibles también en tiempo. Hoy no lo son en tiempo (H13) **ni en el presupuesto global** (H13). Se corrigen los dos (§5.5).
3. **Contrato de cuentas §3.5** dice que el logout revoca los tokens "que acuñó" esa sesión; el código revoca todos los de la cuenta (`delegated.go:818`). Vale el código; §5.9 lo afina.
4. **`hostbinding.go:33-35`** afirma que sin autenticar no se aprende qué dominio vive dónde. El plan pide un endpoint público por dominio (D-S3).
5. **Migración 0013** dice que una sesión nunca sobrevive a su casilla. La señal de borrado necesita una lápida (§5.14).
6. **Plan M1** pide "access token corto"; el perfil que adopta exige ≥ 10 min y recomienda ≥ 1 h (A-S6).
7. **Plan M1** estima L (2-4 semanas). Son unas 8-9 (§11).
8. **`session.go:476-477`** dice que derivar la URL de los headers es seguro. No lo es para un emisor ni para un `htu` (§5.2).
9. **El perfil no permite exigir DPoP** (§9: "this profile does not allow a server to require it"). Esta spec **lo exige siempre**. Es una desviación deliberada y declarada (A-S3): un cliente de terceros que siga el perfil sin DPoP no puede ingresar en Muu.
10. **Ciclo de credenciales §7 ("Proof of the human")** fijó que el camino de contraseña debe rechazar las app passwords o ceder ante OAuth2. La v1 de esta spec decidió lo contrario sin nombrarlo. La v2 lo cumple en lo que importa: una app password **no** da una sesión completa (§5.19).
11. **El perfil §10.3.1** asigna `webpush-vapid` al alcance `mail`. Muu lo pone detrás del alcance `push` (§5.11). Desviación declarada.

## 3. Modelo de amenazas

| # | Amenaza | Qué la frena | Qué queda |
|---|---|---|---|
| T1 | **Teléfono robado y desbloqueado** | Cerrar desde la web: el siguiente request da `sessionRevoked`. La clave no se extrae. El ladrón no puede emparejar otro equipo ni borrar los demás (§5.15). Cambiar la contraseña cierra las sesiones (§5.13). | Mientras no se cierre, lee y envía. |
| T2 | **Refresh token robado, sin la clave** | Atado a la clave DPoP (RFC 9449 §5). | Presentar un token superado cierra la sesión legítima (molestia). |
| T3 | **Refresh token y clave robados** (clave en software) | Rotación con detección de reuso **y** de reintentos repetidos (§5.8 R6); el access token del ladrón muere en cuanto el dueño refresca. | Hasta tres rotaciones (unas horas) de acceso paralelo antes de la revocación. |
| T4 | **App maliciosa que reclama el redirect** | iOS: el callback llega solo a la app que abrió la sesión. Android: Auth Tab. PKCE y `dpop_jkt` atan el código. | Android sin Auth Tab: otra app recibe el código (inútil) y puede hacer fallar ese intento. |
| T5 | **App impostora** que inicia su propio ingreso | Ninguna prueba criptográfica en v1. La página dice en qué equipo y con qué app se va a abrir el correo, nunca aprueba sola, y hay dos avisos. | Una app maliciosa instalada ya puede imitar al navegador (perfil §1.2). |
| T6 | **Phishing** | La app solo usa la hoja del sistema, que muestra el dominio. | La contraseña sigue siendo phisheable. |
| T7 | **Dominio malicioso o mal tipeado en el descubrimiento** | Solo se confía en lo que TLS autentica bajo el dominio; lo demás pide confirmación mostrando el host (§5.18). | Un dominio mal tipeado con su propio Muu recibe la contraseña. |
| T8 | **Usar la sesión en otro host** | La fila guarda el host; se compara en cada request; el `htu` lo incluye; las URLs del objeto de sesión salen de ese host (§5.9). | — |
| T9 | **Enumerar casillas** | Fallos idénticos en cuerpo, tiempo y presupuesto (§5.5). El descubrimiento solo recibe dominios. | El descubrimiento revela que un dominio usa este Muu (D-S3). |
| T10 | **QR robado** | Un uso, 120 s, número tipeado en la web, doble reclamo anula. | Ingeniería social. Sin proximidad. |
| T11 | **Proxy del operador comprometido** | No puede fabricar pruebas DPoP; los `jti` impiden repetir. | Ve la contraseña y el correo en tránsito; puede alterar cuerpos. |
| T12 | **Sesión delegada que se "asciende"** o daña | No puede emparejar, ni administrar dispositivos, ni la marca (§5.11, §5.17). | — |
| T13 | **Agotar el presupuesto global** | Los teléfonos ya adentro no dependen de Dovecot. | Demora de ingresos nuevos, como hoy. |
| T14 | **Registro de clientes abusado** | No hay tabla que llenar (A-S21); la metadata se trata como hostil. | Nombres engañosos. |
| T15 | **Aviso de nuevo dispositivo imitado** | El real no pide contraseña ni enlaza a un formulario. | Es correo. |
| T16 | **App password filtrada usada para entrar** (escalada y persistencia) | §5.19: se reconoce por su hash; solo da una sesión **limitada y atada** a esa app password, y solo si esa app password ya tiene IMAP, SMTP y Sieve. Borrarla en Mailcow cierra la sesión en ≤ 15 min. | Sin clave de la API no se puede reconocer: por defecto no hay ingreso de app (D-S8). Ventana de 5 min tras borrar una app password (§5.19). |
| T17 | **La sesión nueva borra su propio aviso** | El aviso por correo no es el único: los demás dispositivos reciben `device.added` (§5.16), y el registro durable es la lista de dispositivos. | Un usuario con un solo dispositivo y que no mira la lista. |

## 4. Arbitrajes

| # | Decisión | Por qué | Descartado |
|---|---|---|---|
| A-S1 | **Perfil `draft-ietf-mailmaint-oauth-public-08` como contrato**, pinneado, con las desviaciones de §2.2-9 y §2.2-11. | Es el único perfil escrito para "una app, muchos servidores que no la conocen". | OAuth a medida. |
| A-S2 | **Redirect por esquema privado en dominio inverso.** No https reclamado. | §5.4. El perfil lo prohíbe (§4.2). | https reclamado en el host del operador (imposible) o del publicador (un tercero en cada ingreso). |
| A-S3 | **DPoP siempre obligatorio. No existe modo opcional.** | Un solo camino de token. Exigirlo no protege más a la app oficial, pero elimina el camino Bearer entero, su código y sus tests. Desviación declarada en §2.2-9, en la metadata (`muu_dpop_required`) y en `deploy/README.md`. | `optional` como interruptor: dos caminos que mantener; `optional` por defecto: la opción débil como destino. |
| A-S4 | **Solo ES256.** | Secure Enclave y StrongBox son P-256. stdlib. | EdDSA además. |
| A-S5 | **Nonce de servidor obligatorio**, con clave aleatoria por proceso; `jti` en memoria. | El nonce acota la vida de una prueba sin depender del reloj del teléfono. Un reinicio invalida toda prueba previa. RFC 9449 §11.1 no exige guardar el `jti`; se guarda igual porque es lo único que frena una repetición por quien termina el TLS (T11) y cuesta poco. | Tabla de `jti`; no guardar `jti`. |
| A-S6 | **Access token de 1 h** (15 min en sesiones atadas a una app password), opaco, verificado contra la tabla en cada request. | Perfil: ≥ 10 min, recomendado ≥ 1 h. La revocación ya es inmediata. | 5 min; JWT autocontenido. |
| A-S7 | **Refresh token derivado, no guardado**: `HMAC(clave de la sesión, generación)`. | Devuelve exactamente el mismo token en el reintento y autentica cualquier generación vieja sin guardar historial. | Hashes de todas las generaciones. |
| A-S8 | **Rotar siempre**, aunque el perfil permita no rotar con DPoP. | Con la clave en software es la única evidencia de robo. | No rotar (más simple; queda como salida si S4 se complica). |
| A-S9 | **Página de ingreso renderizada por `muud`, sin JavaScript.** | Superficie mínima donde se tipea la contraseña; no depende del service worker ni del bundle. | Ruta de la PWA. |
| A-S10 | **Una tabla `sessions`**, renombrando `delegated_sessions`. | Las sesiones del portal sobreviven; un solo camino de búsqueda y de revocación. | Tabla al lado. |
| A-S11 | **La sesión se ata al host**, y el conjunto de emisores es **cerrado**. | Emisor, `htu` y marca son por host. Un `Host` no previsto no puede volverse emisor. | Derivar el emisor de cualquier `Host`. |
| A-S12 | **Alcance requerido por ruta**, tabla **método → alcance** que gana sobre el mapa capability → alcance; lo no mapeado se niega. | A-M10 por construcción, con pin por test. | Chequeos en cada handler. |
| A-S13 | **Lápidas**: la fila revocada de un dispositivo sobrevive al borrado de la cuenta. | Si no, el teléfono nunca recibe la señal de borrado. | Cascade puro. |
| A-S14 | **Cambio de contraseña en Mailcow cierra las sesiones**, detectado al refrescar por `passwd_update`; si la API no contesta, no se cierra nada. | Es el remedio de T1. Fallar abierto sigue A-3 del ciclo de credenciales. | Sondear todas las casillas. |
| A-S15 | **Una app password no da una sesión completa.** Se reconoce comparando el secreto tipeado con los hashes que la API de Mailcow devuelve; si coincide, la sesión es **atada** (§5.19). Si no se puede comprobar, no hay sesión. | T16 y §2.2-10. Las casillas con 2FA o con proveedor de identidad conservan un camino. | Aceptarlas sin más (v1); rechazarlas siempre (deja afuera a 2FA e IdP); el registro de últimos ingresos de Mailcow (no es fiable, §5.19). |
| A-S16 | **Emparejar por QR solo desde una sesión web que probó la contraseña de la casilla**; confirmación tipeando un número. Última rebanada, independiente. | T10, T12. | Aprobar con un clic. |
| A-S17 | **Dos avisos de nuevo dispositivo**: un mensaje en Recibidos por IMAP APPEND y `device.added` a los demás dispositivos. | El correo solo lo puede borrar la propia sesión nueva (T17). | Solo correo; SMTP a sí mismo. |
| A-S18 | **Descubrimiento con tres respuestas y solo por dominio.** | Evita tipear la contraseña en la puerta equivocada. | Lista de dominios; aceptar direcciones. |
| A-S19 | **Sin CORS en `/oauth/*`.** | H18. El perfil excluye clientes web. | Heredar la política de JMAP. |
| A-S20 | **Tope de 20 dispositivos por cuenta**; al llegar se niega el ingreso. | Desalojar al más viejo le serviría a un atacante. | LRU. |
| A-S21 | **Registro de clientes sin tabla**: el `client_id` es la metadata aceptada, sellada. | El perfil lo permite (§4.3). Desaparecen la tabla, la purga, el tope y T14. | Tabla `oauth_clients`. |
| A-S22 | **Un solo identificador de recurso**: `https://<host>/.well-known/jmap`, comparado por igualdad, y publicado como única entrada de `protected_resources`. | Un único valor en PRM, metadata, autorización y canje. Como `muud` exige el parámetro `resource`, el perfil obliga a publicar `protected_resources` (§3.3.1); con esa única entrada, un cliente que siga §5.2 obtiene el mismo valor. | `protected_resources` con el origen (v1: tres valores distintos); omitirla (v2: contra §3.3.1). |
| A-S23 | **Segundo canje del mismo código**: si trae el `code_verifier` y la clave correctos, se niega y se revoca la sesión del primero; si no, se niega **sin efecto**. | Quien no puede canjear tampoco debe poder cerrar (Android sin Auth Tab). RFC 6749 §4.1.2: negar es MUST, revocar es SHOULD. | Revocar siempre (v1). |
| A-S24 | **Borrar el correo de otro dispositivo solo desde la web con la contraseña de la casilla probada.** Desde un teléfono se puede cerrar otra sesión, no borrarla. | Un teléfono robado no debe poder destruir la bandeja de salida de los demás. | Cualquier sesión con `devices`. |

## 5. Diseño

### 5.1 Topología y rutas

```
internal/oauth/    — metadata, registro sellado, transacción de autorización, PKCE,
                     DPoP (parseo, verificación, nonce, jti), máquina de estados del refresco
internal/session/  — modelo de sesión (kinds, alcances, razones), hook de revocación, barrido
internal/authn/    — clasificador de secreto (¿contraseña de la casilla o app password?)
internal/store/    — sessions.go (reemplaza a delegated.go), oauth.go, signin_seen.go; migraciones 0017 y 0018
internal/jmaphttp/ — rutas, esquema DPoP en requireAuth, alcance por ruta
cmd/muuctl        — `session …`, `discovery print-dns`
web/               — "Tus dispositivos"; "Agregar a tu teléfono" (con la rebanada del QR)
```

| Ruta | Método | Autenticación | Para qué |
|---|---|---|---|
| `/.well-known/oauth-authorization-server` | GET | pública | RFC 8414 |
| `/.well-known/oauth-protected-resource/.well-known/jmap` | GET | pública | RFC 9728 §3.1 |
| `/oauth/register` | POST | pública | RFC 7591, sin token inicial |
| `/oauth/authorize` | GET, POST | se autentica sola | Página de ingreso |
| `/oauth/token` | POST | se autentica sola | Canje, refresco (y emparejamiento) |
| `/oauth/revoke` | POST | se autentica sola | RFC 7009 |
| `/oauth/sessions`, `/oauth/sessions/{id}/revoke`, `/oauth/sessions/revoke-others` | GET, POST | casilla | "Tus dispositivos" |
| `/oauth/discovery` | GET | pública | Confirmación por dominio |
| `/oauth/pairing`, `/oauth/pairing/{id}`, `/oauth/pairing/{id}/approve`, `/oauth/pairing/claim` | — | §5.17 | QR (última rebanada) |

- Las públicas entran al pin del conjunto público (`branding_test.go`), una por una.
- **Conjunto cerrado de emisores** (A-S11): los hosts declarados por una marca, el host de `MUU_JMAP_EXTERNAL_URL` y los de `MUU_OAUTH_HOSTS`. Para cualquier otro `Host`, con `MUU_OAUTH=0`, o si el request llega con un puerto distinto del 443 en el `Host`, **todas** estas rutas contestan el 404 genérico byte a byte (`routes.go:233`). Una instalación que no sirve en 443 no tiene ingreso de app en v1, y `muud` lo dice al arrancar.
- **Tres listas que se mueven juntas** (H16): el matcher de `deploy/Caddyfile:136` gana `/oauth/*` y `/.well-known/oauth-*`; `web/public/sw.js:88-112` y `web/vite.config.ts` ganan los mismos prefijos. Un test las compara con la tabla de rutas.
- **Orden de despliegue:** un service worker viejo ya instalado contesta `/oauth/authorize` con `index.html`. Como toma el control al instalarse (H16), alcanza con **desplegar la web antes de publicar la app**; va escrito en §8.
- **Log del borde** (H17): se tapa `login_hint` y se borran `resp_headers>Location` y `request>headers>DPoP` en `/oauth/*`. `caddy_log_test.go` lo exige.

### 5.2 Emisor, recurso y metadata

- **Emisor** = `https://<host>` para un host del conjunto cerrado. Sin puerto ni path.
- **El esquema nunca sale de `X-Forwarded-Proto`** (H14): siempre `https`. `MUU_OAUTH_ALLOW_HTTP=1` solo para desarrollo.
- **Recurso** (A-S22): exactamente `https://<host>/.well-known/jmap`. Es el valor de `resource` en el PRM, la única entrada de `protected_resources`, y el parámetro en la autorización y en el canje; cualquier otro da `invalid_target`. **El token vale en todos los endpoints que el objeto de sesión de ese host entrega** (`apiUrl`, descarga, subida, EventSource) y en las rutas `/oauth/sessions*` y `/jmap/token` del mismo host (perfil §7.2).
- **El objeto de sesión de una sesión con host arma todas sus URLs con ese host**, nunca con la URL configurada (corrige el efecto de H14: en una puerta genérica distinta de la configurada, la app habría sido mandada a otro host y rechazada). Test que lo pinnea.
- Metadata con `Cache-Control: no-store` y `Vary: Host`.

```json
{
  "issuer": "https://mail.example.com",
  "authorization_endpoint": "https://mail.example.com/oauth/authorize",
  "token_endpoint": "https://mail.example.com/oauth/token",
  "registration_endpoint": "https://mail.example.com/oauth/register",
  "revocation_endpoint": "https://mail.example.com/oauth/revoke",
  "revocation_endpoint_auth_methods_supported": ["none"],
  "response_types_supported": ["code"],
  "grant_types_supported": ["authorization_code", "refresh_token"],
  "token_endpoint_auth_methods_supported": ["none"],
  "code_challenge_methods_supported": ["S256"],
  "authorization_response_iss_parameter_supported": true,
  "dpop_signing_alg_values_supported": ["ES256"],
  "scopes_supported": ["urn:ietf:params:oauth:scope:mail",
    "https://github.com/GrupoNU/muu/ns/scope/devices",
    "https://github.com/GrupoNU/muu/ns/scope/push"],
  "protected_resources": ["https://mail.example.com/.well-known/jmap"],
  "muu_dpop_required": true,
  "muu_discovery_endpoint": "https://mail.example.com/oauth/discovery"
}
```
```json
{
  "resource": "https://mail.example.com/.well-known/jmap",
  "authorization_servers": ["https://mail.example.com"],
  "scopes_supported": ["urn:ietf:params:oauth:scope:mail"],
  "bearer_methods_supported": ["header"],
  "dpop_signing_alg_values_supported": ["ES256"],
  "dpop_bound_access_tokens_required": true,
  "resource_name": "Example Mail"
}
```
(Con la rebanada del QR la metadata gana el grant `…/ns/grant/pairing` y `muu_pairing_endpoint`.)

**Desafíos del recurso.** El 401 sin credencial conserva el desafío Basic de hoy (`auth.go:379-383`) y agrega `WWW-Authenticate: DPoP algs="ES256", resource_metadata="https://mail.example.com/.well-known/oauth-protected-resource/.well-known/jmap"` (RFC 9449 §7.1, RFC 9728 §5.1). Un test con el cliente de terceros de referencia confirma que dos desafíos no lo rompen.

### 5.3 Registro de clientes, sin tabla

Registro dinámico abierto (RFC 7591, perfil §4.1): no hay lista de apps permitidas. La app oficial se registra igual que un build comunitario.

- Obligatorios: `redirect_uris`, `token_endpoint_auth_method: "none"`, `grant_types`, `response_types`, `scope`, `client_name`, y `dpop_bound_access_tokens: true` (sin él: `invalid_client_metadata` / `dpop_required`). Opcionales: `software_id`, `software_version`, `client_uri`, `tos_uri`, `policy_uri`. `logo_uri` se ignora.
- **Redirects** (perfil §4.2): esquema privado, o `http://127.0.0.1/…` y `http://[::1]/…`. El esquema cumple **la gramática exacta** `ALPHA *(ALPHA / DIGIT / "+" / "-" / ".")` (RFC 3986 §3.1), en minúsculas, con al menos un punto, sin `..`, de hasta 64 caracteres; el URI no lleva fragmento. `https` y todo lo demás: `invalid_redirect_uri`. La gramática importa porque el esquema termina dentro de una cabecera CSP (§5.5).
- **`client_id` = `mc1_` + base64url(AEAD(metadata aceptada, canónica))** bajo `Derive("oauth-client-v1")`. No se guarda nada. La metadata aceptada no pasa de 2 KiB. Nunca se emite secreto.
- **La metadata es hostil:** se escapa al mostrarla, se le quitan caracteres de control y de dirección de texto, `client_name` se corta a 40. Nunca se descarga una URL del registro (perfil §9).
- La sesión guarda en su fila el nombre de la app, el `software_id` y el **hash de la metadata**. El refresco exige un `client_id` que abra y cuyo hash coincida, no el mismo texto.
- **Tras rotar la clave maestra** los `client_id` viejos dejan de abrir: `invalid_client`, la app se registra de nuevo (perfil §4.5) y, como la metadata es la misma, sus sesiones siguen.
- Alcances desconocidos se descartan; la respuesta devuelve los aceptados. Límite: 30 registros/min por IP (es una operación sin estado).

```http
POST /oauth/register
Content-Type: application/json

{"client_name":"Muu","software_id":"6f1c2d0e-0000-4000-8000-000000000001","software_version":"1.0.0",
 "redirect_uris":["com.example.muu:/oauth/callback"],"token_endpoint_auth_method":"none",
 "grant_types":["authorization_code","refresh_token"],"response_types":["code"],
 "scope":"urn:ietf:params:oauth:scope:mail https://github.com/GrupoNU/muu/ns/scope/devices https://github.com/GrupoNU/muu/ns/scope/push",
 "dpop_bound_access_tokens":true}
```
```http
HTTP/1.1 201 Created
Cache-Control: no-store

{"client_id":"mc1_AQ3f…","client_id_issued_at":1798000000,"client_name":"Muu", … los mismos campos aceptados … }
```
`com.example.muu` es un marcador: el identificador real depende de D-S1.

### 5.4 El redirect

La app es **un binario**; cada operador tiene **un host distinto** que el binario no conoce.

- **https reclamado en el host del operador: imposible.** Los dominios asociados de iOS van en el entitlement de la app y los hosts de App Links en el manifest (§13).
- **https reclamado en un dominio del publicador: descartado.** Metería al publicador en cada ingreso de cada instalación (contra P4). Y el servidor no puede saber si un `https` lo reclamó una app o es una página: por eso el perfil lo prohíbe (§4.2).
- **Esquema privado: elegido** (RFC 8252 §7.1). iOS: `ASWebAuthenticationSession` entrega el callback solo a la app que abrió la sesión. Android: Auth Tab (Chrome 137+) entrega por callback; si no está, cae a Custom Tabs y otra app puede recibir el código. En todos los casos el código solo se canjea con el `code_verifier` y con la clave cuyo thumbprint viajó en `dpop_jkt` (RFC 9449 §10).
- Lo que ningún redirect resuelve: T5.

`redirect_uri` se compara por igualdad exacta (RFC 9700 §2.1), salvo el puerto en loopback. Con `client_id` o redirect inválidos se muestra un error y **no** se redirige.

### 5.5 La página de ingreso

`GET /oauth/authorize` la sirve `muud`: HTML con un formulario, **sin JavaScript**, con la marca del host.

**Parámetros** (perfil §5.1): `client_id`, `redirect_uri`, `response_type=code`, `scope`, `code_challenge`, `code_challenge_method=S256`, `resource` (§5.2), `state`, `dpop_jkt` (obligatorio), `login_hint` (opcional). Propios, solo para mostrar: `device_name` (≤ 40, saneado) y `device_platform` (`ios` | `android` | otro ⇒ `unknown`). **Un parámetro repetido, salvo `resource`, es `invalid_request`** (perfil §5.1). Lo desconocido se ignora.

**Qué muestra** (texto aprobado):
- Marca del host.
- "**Vas a abrir tu correo en {device_name}, con la app {client_name}.** Si no fuiste vos, cerrá esta página." Los dos nombres los informa la app; la frase no afirma que estén verificados y le pide a la persona que los reconozca. Con el teclado abierto se acorta.
- Dirección (precargada con `login_hint`), contraseña, botón "Entrar".
- "**¿Necesitás ayuda?**" (un `<details>`, sin script): ahí va "Si tu casilla usa verificación en dos pasos o entrás con la cuenta de tu organización, usá una contraseña de aplicación con acceso a correo, envío y filtros", y el contacto de soporte de la marca si existe.
- **Nada depende de si la dirección existe**: ni avatar ni nombre antes de probar la contraseña.

**Cabeceras.**
```
Content-Security-Policy: default-src 'none'; style-src 'self'; img-src 'self'; font-src 'self';
                         form-action 'self' com.example.muu:; frame-ancestors 'none'; base-uri 'none'
Cache-Control: no-store
Referrer-Policy: no-referrer
X-Frame-Options: DENY
Cross-Origin-Opener-Policy: same-origin
```
`form-action` lleva el esquema del redirect ya validado (o `http://127.0.0.1:* http://[::1]:*`): Chromium y Safari aplican `form-action` a los redirects que siguen a un formulario; Firefox no, así que probar solo en Firefox oculta la rotura. Que acepten un esquema privado ahí **no tiene fuente primaria**: spike V-2, con plan B (página de éxito con un enlace "Volver a la app").

**CSRF y transacción.** El GET valida todo y devuelve un campo oculto `txn` (los parámetros validados, un vencimiento de 10 min y un id aleatorio, sellados con AEAD bajo `Derive("oauth-authz-txn-v1")`) y una cookie `__Host-muu_authz_<8 hex del id>` (HttpOnly, Secure, SameSite=Strict, Path=/, 10 min) cuyo hash va dentro de `txn`. El nombre lleva el id para que dos ingresos abiertos a la vez no se pisen. El POST exige cookie y `txn` coincidentes y vigentes, `Origin` igual al emisor y, si viene, `Sec-Fetch-Site: same-origin`. **No hay cookie de sesión del servidor de autorización**: cada autorización pide la contraseña (RFC 8252 §8.6).

**Validación.** Por el mismo mecanismo que Basic (H12), expuesto como función que no escribe HTTP: bloqueo por IP+cuenta, presupuesto global, store antes que Dovecot, coalescencia. No usa la caché de credenciales. Después de un LOGIN correcto, **clasifica el secreto** (§5.19).

**Fallos indistinguibles.** "Dirección o contraseña incorrectas" es una sola respuesta para contraseña incorrecta, casilla no aprovisionada y dirección mal formada. Además:
- **Tiempo:** todo fallo se entrega no antes de `MUU_OAUTH_FAILURE_FLOOR` (3 s); una métrica cuenta las veces que el fallo real tardó más.
- **Presupuesto** (corrige H13): el intento contra una casilla no aprovisionada **descuenta del presupuesto global lo mismo** que una contraseña incorrecta. Si no, se puede llevar el presupuesto al borde y leer en él si una dirección existe. El cambio va en la función compartida, así que vale también para Basic.
- **Parte por IP:** como ahora cualquier dirección inventada descuenta, una sola IP podría vaciar el presupuesto de todos con 20 pedidos. Una IP no puede gastar más de **5 de los 20**; al llegar recibe `429` ella sola, sin descontar más, sea cual sea el motivo del fallo (así el tope no distingue casilla inexistente de contraseña incorrecta). Solo rige cuando `MUU_TRUSTED_PROXIES` permite conocer la IP real; sin eso todas las IP son una (`clientip.go:13-25`) y el tope dejaría el presupuesto en 5 para todos.

**Después de un secreto correcto** (y solo entonces):

| Situación | Qué ve la persona | `data-code` |
|---|---|---|
| Contraseña de la casilla, cuenta normal o de solo lectura | Vuelve a la app | — |
| App password con IMAP, SMTP y Sieve, activa | Vuelve a la app, con una sesión **atada** (§5.19) | — |
| App password sin alguno de los tres, o la propia credencial de Muu | "Esa contraseña de aplicación no alcanza. Creá una con acceso a correo, envío y filtros." | `app_password_scope` |
| No se pudo comprobar qué clase de secreto es | "No pudimos comprobar tu ingreso. Probá de nuevo en unos minutos." (o lo que fije D-S8) | `unverifiable` |
| Suspendida / deshabilitada / en borrado | "Tu casilla está suspendida. Hablá con quien la administra." | `suspended` / `disabled` / `deleting` |
| Credencial de Muu revocada en Mailcow | "Muu perdió el acceso a tu casilla. Quien la administra tiene que repararlo." | `credential_revoked` |
| Dominio de otra puerta | "Esta casilla ingresa por **mail.example.org**" con el enlace | `wrong_host` |
| 20 dispositivos | "Llegaste al máximo de dispositivos. Cerrá alguno desde la web." | `too_many_devices` |

Sin código emitido, la app recibe `error=access_denied` con `iss` y `state`. El motivo no viaja en el redirect.

**Lugar para 2FA y proveedor de identidad.** La validación es un paso detrás de una interfaz. La fase B agrega "Continuar con Mailcow" como otro paso; passkeys, un script chico con su hash en `script-src`. La app no cambia en ninguno de los dos casos. La página no supone que el cliente sea una app, que es todo lo que la fase C necesita de M1.

### 5.6 El código de autorización

256 bits, se guarda su SHA-256. Vence a los **10 minutos exactos** (único valor que cumple el perfil §5.5 y RFC 6749 §4.1.2). Atado a cliente, redirect, `code_challenge`, `dpop_jkt`, cuenta, host, alcances, clase de ingreso y nombre de dispositivo.

**Segundo canje** (A-S23): con `code_verifier` y clave correctos ⇒ se niega (`code_invalid`) y se revoca la sesión que produjo el primero (`code_reuse`); la app empieza de nuevo. Sin ellos ⇒ `code_invalid` **sin ningún efecto**. Consecuencia declarada: si la respuesta del canje se pierde, la persona ingresa otra vez y recibe dos avisos de nuevo dispositivo.

Respuesta: `303` a `redirect_uri?code=…&state=…&iss=https%3A%2F%2Fmail.example.com` (RFC 9207 §2).

### 5.7 Endpoint de tokens y DPoP

`POST /oauth/token`, `application/x-www-form-urlencoded`. Límite: 60/min por IP y 30/min por sesión. **Todo error es `400`**, también `invalid_client` (perfil §6.2); las únicas excepciones son `429` y `503`. Parámetros repetidos: `invalid_request`.

**Canje:** `grant_type=authorization_code`, `code`, `code_verifier`, `client_id`, `redirect_uri`, `resource`. Se vuelve a comprobar el estado de la cuenta y el vínculo de host. La sesión, los avisos pendientes y la fila de auditoría nacen en **una transacción**.

**Prueba DPoP** (RFC 9449 §4.3), en este orden:
1. Exactamente un header `DPoP` (más de uno: `invalid_dpop_proof`); JWT ≤ 4 KiB; `typ = dpop+jwt`; `alg = ES256`; `jwk` EC P-256, punto sobre la curva, sin parte privada.
2. Firma válida (`R‖S` de 64 bytes, no ASN.1).
3. `htm` = método; `htu` = `https://<host de la sesión o del request><path>`, tras normalización de sintaxis, ignorando query y fragmento.
4. `nonce` vigente; si no: `use_dpop_nonce` con `DPoP-Nonce` (400 en tokens; 401 en recursos, RFC 9449 §8-§9).
5. `iat` a no más de 15 min del reloj del servidor (`clock_skew`).
6. `jti` de 16 a 64 caracteres, no visto para ese thumbprint en la ventana del nonce. Se guarda su hash.
7. Thumbprint (RFC 7638) igual al `dpop_jkt` del código o de la sesión. Si no: en el endpoint de tokens, `invalid_dpop_proof` / `dpop_key_mismatch`; **en un recurso, `invalid_token`** (RFC 9449 §7.1).
8. En recursos: `ath` = SHA-256 del access token.

**Nonce.** `base64url(época ‖ HMAC(clave, época))`, época de 5 min; valen la actual y la anterior. Clave aleatoria por proceso, distinta para tokens y recursos. Toda respuesta trae `DPoP-Nonce` vigente.

**`jti`.** En memoria, un conjunto por sesión, tope de 4096; al tope, `429` con `Retry-After`. Un reinicio borra el conjunto y cambia la clave del nonce.

**Restricción declarada:** un solo proceso `muud`. Con réplicas, nonce y `jti` deben compartirse.

```http
POST /oauth/token
Content-Type: application/x-www-form-urlencoded
DPoP: eyJ0eXAiOiJkcG9wK2p3dCIsImFsZyI6IkVTMjU2IiwiandrIjp7…

grant_type=authorization_code&code=Qm9…&code_verifier=dBjf…&client_id=mc1_AQ3f…
&redirect_uri=com.example.muu%3A%2Foauth%2Fcallback&resource=https%3A%2F%2Fmail.example.com%2F.well-known%2Fjmap
```
```http
HTTP/1.1 200 OK
Cache-Control: no-store
DPoP-Nonce: AAAB9c…

{"token_type":"DPoP","access_token":"mat1_9vXk…","expires_in":3600,
 "refresh_token":"mrt1_AAEC…","scope":"urn:ietf:params:oauth:scope:mail https://github.com/GrupoNU/muu/ns/scope/devices https://github.com/GrupoNU/muu/ns/scope/push",
 "muu_device_id":"dv_k3J9s0QxT1u2V3w4X5y6Zg","muu_login":"ana@example.com","muu_limited":false,
 "muu_jmap_session":"https://mail.example.com/.well-known/jmap"}
```
Sin `accountId`, a propósito (A-M7). `muu_limited: true` marca una sesión atada (§5.19).

### 5.8 Rotación del refresh token

**Forma.** `mrt1_` + base64url( `sid` (16 bytes) ‖ `gen` (uint32) ‖ `mac` (32 bytes) ), `mac = HMAC-SHA256(k_s, "rt" ‖ sid ‖ gen)`. `k_s`: 32 bytes por sesión, sellados con el keyring (AAD = id de sesión). El servidor guarda `rt_gen`, `rt_confirmed` y `rt_retry_streak`.

**Access tokens con generación.** `mat1_` + 32 bytes; se guarda el SHA-256. La fila tiene **dos casillas, cada una con su generación**: `token_hash` + `token_gen` (el vigente) y `prev_token_hash` + `prev_token_gen` + `prev_token_expires_at`.

**Vida.** No vence mientras se use; vence a los 90 días sin refrescar (`MUU_DEVICE_SESSION_IDLE`). Sin techo por defecto. (El perfil §6.5 lo deja en "SHOULD NOT expire"; un techo es decisión del operador.)

**Reglas.** Todo refresco corre en una transacción con `SELECT … FOR UPDATE`. `g` = `rt_gen`, `t` = generación del token presentado.

| Regla | Condición | Qué hace el servidor |
|---|---|---|
| **R0** | `mac` inválido, `sid` desconocido, o `t > g` | `invalid_grant` / `token_invalid`. **No revoca nada.** |
| **R1** — vigente | `t = g` | Confirma `g`, pasa a `g+1`, `rt_confirmed = false`. El access token vigente pasa a la casilla anterior **con su generación** y vale hasta su propio vencimiento mientras `g+1` no se confirme. Emite `AT(g+1)` y devuelve `RT(g+1)`. Si la generación `g` se había resuelto sin R2, `rt_retry_streak = 0`. |
| **R2** — respuesta perdida | `t = g−1` y `rt_confirmed = false` | No avanza. Devuelve **el mismo** `RT(g)`. Emite un access token **nuevo** de generación `g` y **anula en el acto** el que había emitido el R1 (o el R2 anterior), cerrando los streams SSE abiertos con él: quien lo tenía no era quien recibe esta respuesta. **No toca la casilla anterior**: el access token de la generación `g−1` es el único que el cliente legítimo tiene, y sigue valiendo hasta su vencimiento. Marca la generación como "resuelta con R2". |
| **R3** — confirmación | Un access token **cuya generación es `rt_gen`** se usa con éxito en un recurso, **o** `RT(g)` llega al endpoint de tokens | `rt_confirmed = true`; el access token de la generación anterior pasa a valer 60 s más. Un token de la generación anterior, aunque esté en gracia, **no confirma nada**. Un request que falla la autenticación, tampoco. |
| **R4** — reuso | `mac` válido y (`t < g−1`, o `t = g−1` con `rt_confirmed = true`) | Revoca (`refresh_reuse`). `invalid_grant` / `refresh_reuse`. Se evalúa **antes** que la prueba DPoP y que cualquier otro parámetro (perfil §6.4; aplicarlo a la cabecera DPoP es lectura nuestra del "any other parameters"), también en `/oauth/revoke`. |
| **R5** | Sesión revocada o vencida | `invalid_grant` / `session_revoked` o `session_expired`, con la señal de §5.14. |
| **R6** — reintentos repetidos | Al pasar de generación con la anterior "resuelta con R2": `rt_retry_streak += 1`. Al llegar a **3** | Revoca (`refresh_reuse`). Es la regla del perfil §9: reintentos del token anterior en rotaciones sucesivas son indicio de copia. |

Orden: R0, R5, R4, luego DPoP, cliente (`client_id` abre y su hash coincide) y estado de la cuenta; al final R1 o R2, y R6 al avanzar. La respuesta se escribe después del commit; si el commit falla, `503`.

**Por qué R6 y la anulación de R2.** Sin ellas, quien copió token y clave puede refrescar antes que el dueño, no usar su access token, dejar que el dueño caiga en R2 y quedar los dos con el mismo token para siempre, sin que R4 dispare nunca. Con R2 anulando el token del R1, el ladrón pierde su acceso cada vez que el dueño refresca; con R6, a la tercera rotación seguida así, la sesión se cierra. Tres respuestas perdidas en tres rotaciones seguidas es rarísimo en un cliente legítimo; cuando pase, vuelve a ingresar.

**Casos de red mala.**
- La respuesta se pierde y el cliente reintenta: R2, las veces que haga falta dentro de esa generación.
- El servidor hizo R1, la respuesta se perdió, y el cliente hace **otro request con el access token viejo** antes de reintentar: ese token es de la generación anterior, no confirma (R3); el reintento cae en R2. (Sin la generación guardada, este caso cerraba la sesión de un usuario legítimo.)
- `muud` cae entre el commit y la respuesta: R2.
- El cliente usa el access token nuevo antes de guardar el refresh nuevo, y muere: confirmó; solo tiene `RT(g−1)` ⇒ R4. Costo de violar §5.20-1.
- Dos refrescos simultáneos con `RT(g)`: R1 y R2; vale el access token del segundo. El cliente no debe hacerlo (§5.20-1).
- Backup restaurado con un token viejo y la misma clave: R4.

### 5.9 Uso en los recursos

```http
POST /jmap/api
Authorization: DPoP mat1_9vXk…
DPoP: eyJ0eXAiOiJkcG9wK2p3dCIsI…
```

**Cada esquema resuelve un solo `kind`:** `DPoP mat1_…` solo filas `device`; `Bearer mds1_…` solo filas `delegated`. Un token de un kind presentado por el otro esquema es `tokenInvalid`. (Así el código delegado de hoy nunca lee una fila de dispositivo con `absolute_expires_at` NULL.)

En orden: hash → fila; revocada o vencida ⇒ §5.14; **host de la fila = host del request**; prueba DPoP; estado de la cuenta (`refuseAccountLifecycle`, sin cambios); vínculo de dominio (`admitHost`, sin cambios); alcance (§5.11); R3; `last_seen_at` con el límite de una escritura por minuto.

- "Vencida" para una fila de dispositivo es: el access token presentado venció (`tokenExpired`, refrescar) o la sesión pasó su inactividad o su techo (`sessionRevoked` con `idle_expired` / `max_lifetime`). `sessions.expires_at` es el vencimiento del **access token**, no de la sesión.
- La sesión válida se sirve aunque el presupuesto de rechazos de su IP esté agotado (`delegated.go:500-506`).
- Los tokens cortos de `/jmap/token` quedan **atados a la sesión** que los acuñó (hoy son por cuenta, H10) y mueren con ella.
- **Streams SSE** (H11): la suscripción registra la sesión y el hash del access token con que se abrió. Revocar la sesión, suspender o borrar la cuenta, o anular ese token (R2) **cierra el stream**. Un stream no se corta porque su token venza de viejo: vive mientras viva la sesión.

### 5.10 La tabla de sesiones

Migración 0018: `ALTER TABLE delegated_sessions RENAME TO sessions` y columnas nuevas. (La 0017 es la tabla `signin_seen`, que sale antes con E2.)

| Columna | Tipo | delegated | device |
|---|---|---|---|
| `id` | bigint PK | interno | interno |
| `public_id` | text UNIQUE NOT NULL | `ss_` + 22 caracteres (cambia en cada renovación, como la fila) | `dv_` + 22 caracteres: **el id de dispositivo** (§7) |
| `kind` | text CHECK (`delegated`,`device`,`browser`) | `delegated` | `device` |
| `account_id` | bigint FK, `ON DELETE SET NULL` | cuenta | principal del ingreso |
| `host` | text NULL | host del canje (NULL en filas viejas) | emisor |
| `issuer` | text NULL (era NOT NULL) | `iss` del portal | NULL |
| `token_hash`, `token_gen` | bytea UNIQUE, int | hash de `mds1_`, 0 | access token vigente y su generación |
| `prev_token_hash`, `prev_token_gen`, `prev_token_expires_at` | | — | el anterior |
| `expires_at` | timestamptz | deslizante 12 h | vencimiento del access token vigente |
| `absolute_expires_at` | timestamptz **NULL** | techo 7 d | NULL salvo `MUU_DEVICE_SESSION_MAX` |
| `idle_expires_at` | timestamptz NULL | — | último refresco + inactividad |
| `rt_key_sealed`, `rt_gen`, `rt_confirmed`, `rt_retry_streak`, `rt_gen_retried` | | — | §5.8 |
| `dpop_jkt` | text NULL | — | thumbprint |
| `scopes` | text[] NOT NULL | `{mail}` (§5.11) | los concedidos |
| `authn` | text | `delegated` | `mailbox_password` \| `app_password` \| `unverified` \| `pairing` |
| `app_password_id` | bigint NULL | — | la app password a la que está atada (§5.19) |
| `app_password_checked_at` | timestamptz NULL | — | última comprobación exitosa |
| `trusted_at` | timestamptz NULL | — | fin de la observación (§5.19-5); NULL = todavía en observación |
| `paired_by` | text NULL | — | quién aprobó el QR |
| `client_name`, `client_software_id`, `client_hash` | text, text, bytea | — | del registro sellado (§5.3) |
| `device_name`, `device_platform`, `user_agent` | text | — | no verificados, saneados |
| `created_ip`, `last_seen_ip` | inet NULL | — | si `MUU_SESSIONS_RECORD_IP=1` |
| `pw_marker` | text NULL | — | `passwd_update` visto al ingresar |
| `created_at`, `last_seen_at`, `revoked_at` | existentes | | |
| `revoked_reason` | text NULL | código | código (§6.3) |
| `wipe`, `wipe_signaled_at` | bool, timestamptz | — | §5.14 |
| `hook_done_at` | timestamptz NULL | §7 | §7 |
| `notice_state` | text | — | `pending` \| `sent` \| `failed` \| `skipped` |

Restricciones: `account_id IS NOT NULL OR revoked_at IS NOT NULL`; `kind = 'device'` exige `host`, `rt_key_sealed`, `dpop_jkt` y `client_hash`. Tablas nuevas: `oauth_codes` (hash, vínculos de §5.6, expires_at, used_at, session_id) y, con la rebanada del QR, `oauth_pairings`. `delegated_jti` no cambia.

**Borrar una cuenta.** Con `SET NULL` y esa restricción, borrar una cuenta que tiene una sesión **sin revocar** falla. Por eso el borrado **revoca todas las sesiones de la cuenta en la misma transacción que el `DELETE`** (razón `account_deleted`), tanto en la purga de `muud` como en `muuctl`. No depende de que la revocación previa de H9 haya funcionado (que junta errores y sigue). Vale también para las delegadas, que hoy se van por cascade.

El comportamiento de las sesiones delegadas en el cable no cambia.

### 5.11 Alcances: negar por defecto (A-M10)

| Alcance | Qué concede |
|---|---|
| `urn:ietf:params:oauth:scope:mail` (perfil §10.1.5) | JMAP core, mail, submission, vacationresponse, sieve, quota; blobs; EventSource; las capabilities propias de correo de Muu; firma del proxy de imágenes, verificación de reenvío, `/jmap/token`. |
| `https://github.com/GrupoNU/muu/ns/scope/devices` | Listar y cerrar **otras** sesiones del ingreso. Ver y cerrar la propia no lo requiere. |
| `https://github.com/GrupoNU/muu/ns/scope/push` | `PushSubscription/*` (§7). |
| `https://github.com/GrupoNU/muu/ns/scope/brand-admin` | Administración de marca. La app oficial no lo pide. |

- La tabla de rutas gana el campo `scope` (`routes.go:39-77`). Una ruta autenticada sin alcance declarado se niega a toda sesión con alcances. Pin por test.
- JMAP, dos tablas: **método → alcance**, que gana, y capability → alcance. La primera tiene hoy una entrada: `PushSubscription/get` y `/set` → `push` (son métodos de `core`, que por la segunda tabla caerían en `mail`). Sin el alcance, el método responde `forbidden` y el objeto de sesión no anuncia ni `…/ns/push` ni `urn:ietf:params:jmap:webpush-vapid`. Es la desviación de §2.2-11.
- El objeto de sesión de una sesión con alcances anuncia solo las capabilities cubiertas; `using` con otra da `unknownCapability`. Una capability o un método nuevo sin entrada hace fallar un test.
- Se concede la intersección de lo pedido, lo registrado, lo conocido **y lo que la clase de ingreso permite**:

| Quién | Conjunto |
|---|---|
| Basic con la contraseña de la casilla (o sin poder clasificar, §5.21) | `mail`, `devices`, `brand-admin` (igual que hoy) |
| Basic con una app password | `mail` |
| **Sesión delegada** | **`mail`**. Sin `devices` (un portal, o quien robe una sesión de portal, no puede cerrar ni borrar los teléfonos de la casilla) y sin `brand-admin`. *Cambio respecto de hoy:* el contrato de cuentas §3.4 lista las rutas de marca entre las que aceptan una sesión delegada; quitarlo va en su registro de cambios (§8). |
| Dispositivo, `authn = mailbox_password` o `pairing` | lo pedido entre `mail`, `devices`, `push`; `devices` no se ejerce mientras `trusted_at` sea NULL (§5.19-5) |
| Dispositivo, `authn = app_password` o `unverified` | `mail`, `push` |

- Falta de alcance en una ruta: `403` con `WWW-Authenticate: DPoP error="insufficient_scope"` y `code: insufficientScope`.

### 5.12 Un ingreso, varias cuentas (A-M7): el cable, no el interior

Lo que una app instalada no puede corregir es el cable, y eso queda fijado:
- La respuesta de tokens **no nombra cuentas**; `muu_login` es la dirección del principal, para mostrar.
- Las cuentas se leen de `accounts` y `primaryAccounts` del objeto de sesión JMAP (RFC 8620 §1.6.2).
- Un `accountId` que la sesión no alcanza da `accountNotFound`. Hoy lo validan 12 sitios en los handlers (H15); un test lo pinnea para una sesión de dispositivo.
- La API de dispositivos lista las sesiones **del ingreso**; la señal de borrado alcanza a todo lo de ese ingreso.
- `session.Info.Accounts()` devuelve los ids de cuenta alcanzables (hoy, uno).

**No se hace** el refactor de `Identity` ni de los 12 sitios: se hará cuando exista compartir.

### 5.13 Revocación

Un único punto, generalizando el de hoy (H9): `RevokeSessions(filtro, razón, wipe)`. Tras el commit: anula los tokens cortos de esas sesiones, cierra sus streams, llama al hook (§7), audita con la dirección copiada en la fila (H21: una lápida puede no tener cuenta).

Una revocación escrita por otro proceso (`muuctl`) vale desde el siguiente request; cerrar streams y llamar al hook lo hace el barrido de `muud`, que recorre las filas con `hook_done_at` NULL cada 30 s.

| Suceso | Razón | `wipe` |
|---|---|---|
| La persona cierra un dispositivo desde la web | `user_revoked` | según la casilla (marcada por defecto), §5.15 |
| La persona cierra otro dispositivo desde un teléfono | `user_revoked` | siempre `false` (A-S24) |
| La app quita la cuenta (`/oauth/revoke`) | `user_signed_out` | la app borra sola |
| `muuctl session revoke [-wipe]` | `admin_revoked` | según `-wipe` |
| Suspender la cuenta (`cmd/muud/accounts.go:338`) | `account_suspended` | no |
| Borrar la cuenta (misma transacción, §5.10) | `account_deleted` | sí |
| Deshabilitar (`muuctl account disable`): el barrido, en ≤ 5 min; cada request ya se rechaza con `disabled` (`auth.go:294`) | `account_disabled` | no |
| Diagnóstico `revoked` de la credencial de Muu (`diagnose.go:411`) | `credential_revoked` | no |
| Cambió la contraseña de la casilla | `password_changed` | no |
| La app password de una sesión atada ya no existe, está inactiva o perdió un protocolo | `app_password_revoked` | no |
| Token superado o reintentos repetidos (R4, R6) | `refresh_reuse` | no |
| Código canjeado dos veces con prueba correcta | `code_reuse` | no |
| Inactividad / techo | `idle_expired` / `max_lifetime` | no |

**Cambio de contraseña de la casilla.**
- *Hoy:* nada lo detecta (H19). Basic deja de valer en ≤ 10 min; las delegadas no se enteran; la credencial de Muu es independiente.
- *Diseño (A-S14):* Mailcow actualiza `attributes.passwd_update` en sus tres caminos de cambio, solo con `authsource = 'mailcow'` (§13). Cada sesión guarda en `pw_marker` el valor visto al nacer (una sesión por QR copia el valor leído al aprobar). **En cada refresco**, con clave de la API, se lee la casilla (caché de 5 min) y se revocan las sesiones de dispositivo de esa cuenta **cuyo `pw_marker` difiere del valor actual**. Se comparan marcadores, no fechas. Latencia máxima: la vida del access token.
- API caída o sin clave: no se revoca (`unknown`, métrica). Casillas con proveedor de identidad: sin detección.
- `MUU_SESSIONS_REVOKE_ON_PASSWORD_CHANGE=1` (D-S2). Verificado en el código de Mailcow, no en una instalación: V-1.

### 5.14 La señal de borrado remoto

Una sesión revocada queda como **lápida**. Cualquier request que presente un token de esa fila recibe:

```http
HTTP/1.1 401 Unauthorized
WWW-Authenticate: DPoP error="invalid_token"
Content-Type: application/problem+json

{"type":"about:blank","status":401,"code":"sessionRevoked","reason":"user_revoked","wipe":true}
```
```json
{"error":"invalid_grant","muu_code":"session_revoked","muu_reason":"user_revoked","muu_wipe":true}
```

- Alcanza con reconocer el token (no exige una prueba DPoP válida).
- La primera vez que se sirve se graba `wipe_signaled_at`. La web muestra "**Señal de borrado entregada el …**" o "**Pendiente: ese dispositivo todavía no se conectó**". Nunca "borrado verificado", y nunca "al instante".
- `wipe` es un booleano aparte de `reason` (A-M8); ausente es `false`.
- **Cuánto dura la lápida.** `MUU_SESSION_TOMBSTONE` (30 días), con dos excepciones: una lápida con `wipe = true` y `wipe_signaled_at` NULL no se purga antes de la inactividad configurada (90 días): la señal no puede degradarse antes que una sesión normal; y **ninguna lápida se purga mientras `hook_done_at` sea NULL** (§7).
- Después de la purga el teléfono recibe `tokenInvalid`, pide ingresar de nuevo y no borra por orden del servidor; la regla §5.20-9 cubre ese resto.

### 5.15 "Tus dispositivos"

```http
GET /oauth/sessions
```
```json
{"sessions":[
  {"id":"dv_k3J9s0QxT1u2V3w4X5y6Zg","kind":"device","current":false,"state":"active",
   "clientName":"Muu","deviceName":"Pixel","platform":"android","hardwareBound":true,
   "authn":"mailbox_password","limited":false,
   "createdAt":"2026-12-23T14:02:11.000Z","lastSeenAt":"2026-12-23T18:40:00.000Z"},
  {"id":"dv_8Hq2…","kind":"device","current":false,"state":"revoked","reason":"user_revoked",
   "wipe":true,"wipeSignaledAt":null,"clientName":"Muu","deviceName":"iPhone","platform":"ios",
   "hardwareBound":true,"authn":"pairing","limited":false,
   "createdAt":"2026-11-02T09:00:00.000Z","revokedAt":"2026-12-20T10:00:00.000Z"}
]}
```
- `state`: `active` | `revoked` | `expired` (pasó su inactividad o su techo, calculado al leer; no depende del barrido) | desconocido ⇒ `unknown`.
- Sin ubicación. La IP se guarda para el operador y la auditoría, no se muestra.
- `POST /oauth/sessions/{id}/revoke` con `{"wipe": true}` → 204, idempotente; id ajeno o inexistente → 404 genérico. `POST /oauth/sessions/revoke-others` → `{"revoked": 3}`.
- **`wipe: true` sobre otro dispositivo solo se honra si quien lo pide es la web con la contraseña de la casilla probada** (Basic clasificado, §5.21). Pedido desde un teléfono, o desde la web con una app password, la sesión se cierra con `wipe: false` y la respuesta lo dice (`{"wipe": false}`). Lo local se re-sincroniza; una bandeja de salida sin enviar, no.
- **Pantalla web** (Ajustes → Cuenta → "Tus dispositivos"): una fila por dispositivo; "Cerrar sesión" abre un diálogo con la casilla "**Borrar el correo guardado en ese dispositivo**", **marcada por defecto**, y la aclaración "Se borra cuando ese dispositivo se conecte"; "Cerrar todas las demás"; y, con la rebanada del QR, "Agregar a tu teléfono". Los nombres se muestran como texto.
- **En la app** (M5): la misma API, sin la casilla de borrado para otros dispositivos.

### 5.16 Avisos de nuevo dispositivo

Al crear una sesión de dispositivo:
1. En la **misma transacción**, `notice_state = 'pending'`: un trabajador agrega a Recibidos, por IMAP APPEND (`internal/imap/append.go:34`), "Nuevo dispositivo con acceso a tu correo": equipo y app que se informaron, fecha, enlace a "Tus dispositivos", "Si no fuiste vos, cerrá esa sesión y cambiá tu contraseña". Idioma de la cuenta (`store/prefs.go:178`). Headers `Auto-Submitted: auto-generated` y `X-Muu-Notice: new-device`. Nunca pide la contraseña ni enlaza a un formulario. Reintentos con backoff; un fallo no impide el ingreso. Funciona en casillas de solo lectura.
2. **`device.added` para las demás sesiones de dispositivo del ingreso**, por `session.NoticeSink.Enqueue(ctx, accountID, exceptSessionID, kind, data)`, que M2 implementa. M1 la llama **después** del commit de la sesión; es de mejor esfuerzo y su error se registra y no afecta al ingreso. El aviso por correo sí nace en la transacción (`notice_state = 'pending'`). No depende del correo: la sesión nueva tiene alcance `mail` y puede borrar el mensaje antes de que nadie lo vea (T17). M2 reserva el `kind` `device.added` en `noticeKinds`; su contenido lo define la spec de push.

El registro durable es la lista de dispositivos. `MUU_NEW_DEVICE_NOTICE=1` (D-S4).

### 5.17 Emparejamiento por QR (última rebanada, independiente)

No es parte del primer ingreso que funciona; se construye al final y nada depende de él. El lado autenticado **muestra**; el teléfono **escanea**.

1. **Web** → `POST /oauth/pairing`. Solo desde la web con **la contraseña de la casilla probada** (Basic clasificado `mailbox_password`). Una app password, una sesión delegada o un teléfono reciben el 404 genérico. Sin clasificador (sin clave de la API), el QR no existe en esa instalación. Límite: 6 por hora por cuenta.
   ```json
   {"id":"pr_4f…","qr":"https://mail.example.com/pair#v=1&c=9Qm2…","expiresIn":120}
   ```
   128 bits, un uso, se guarda el hash, en el **fragmento**. Los **120 s corren desde la creación** y no se renuevan con el reclamo. La web muestra la cuenta regresiva y, al vencer o anularse, "**Crear otro código**" (otro `POST`).
2. **Teléfono** escanea, muestra "Vas a agregar una cuenta de **mail.example.com**" y pide confirmar. Lee la metadata, se registra y:
   ```http
   POST /oauth/pairing/claim
   DPoP: <prueba>

   {"code":"9Qm2…","client_id":"mc1_AQ3f…","code_challenge":"E9Mel…","device_name":"Pixel","device_platform":"android"}
   ```
   ```json
   {"matchCode":"47","interval":2,"expiresIn":97}
   ```
   El primer reclamo gana; **un segundo reclamo anula el emparejamiento para los dos**.
3. **Web** consulta `GET /oauth/pairing/{id}` y muestra "**Vas a abrir tu correo en Pixel, con la app Muu.** Escribí el número que muestra tu teléfono. Nunca escribas un número que te dicte otra persona." `POST /oauth/pairing/{id}/approve {"matchCode":"47"}`, con la credencial Basic en el request. Un intento.
4. **Teléfono** consulta `POST /oauth/token` con `grant_type=https://github.com/GrupoNU/muu/ns/grant/pairing`, `code`, `code_verifier`, `client_id` y prueba DPoP con la clave del reclamo: `authorization_pending`, `slow_down`, `access_denied`, `expired_token` (RFC 8628 §3.5) o los tokens. **Antes de guardar la cuenta la app muestra `muu_login`** ("Vas a agregar ana@example.com") y pide confirmar: es la defensa contra el sentido inverso, donde un atacante hace escanear a la víctima un QR de **su** cuenta (RFC 10027 §4.2).

Sesión `kind = device`, `authn = pairing`, con los dos avisos y el tope. `MUU_PAIRING=1`.

**Dos condiciones para la fase C**, escritas ahora para que no se pierdan: cuando la web deje de mandar la contraseña en cada request, aprobar un emparejamiento debe **volver a pedirla**; y un script en la PWA que hoy pudiera crear y aprobar un emparejamiento no gana nada que no tenga ya (H3), pero con la fase C eso pasaría a ser una escalada.

### 5.18 Descubrimiento

**La app**, con `ana@example.com`, usa solo `example.com`:

| Fuente | Confianza |
|---|---|
| PACC, si el dominio lo publica: `https://ua-auto-config.example.com/.well-known/user-agent-configuration.json`, validado contra el TXT `_ua-auto-config.example.com` | TLS bajo el dominio ⇒ autoritativa |
| `https://example.com/.well-known/jmap` (RFC 8620 §2.2) | TLS del dominio ⇒ autoritativa |
| SRV `_jmap._tcp.example.com` | DNS sin autenticar ⇒ autoritativa solo si el destino comparte dominio registrable; si no, confirmación explícita |
| Adivinar `mail.` y `webmail.` | Último recurso, siempre con confirmación explícita |

Para cada host candidato: (1) `GET https://H/oauth/discovery?domain=example.com`; (2) metadata sin seguir redirects (perfil §2.1), emisor = origen de `H`; (3) mostrar host y marca; (4) abrir el ingreso. Solo TLS válido.

`muud` **no sirve** el documento PACC (recortado: el borrador cambia y describe todo el correo del dominio, no solo Muu). La app sí lo **consulta** si un dominio lo publica.

**El endpoint de confirmación** (`MUU_DISCOVERY=1`; 30/min por IP):
```json
{"domain":"example.com","status":"here","issuer":"https://mail.example.com",
 "jmapSessionUrl":"https://mail.example.com/.well-known/jmap"}
```
| `status` | Cuándo | Trae |
|---|---|---|
| `here` | Este host declara el dominio; o es genérico, nadie lo declara y hay al menos una cuenta de ese dominio | `issuer`, `jmapSessionUrl` |
| `elsewhere` | Exactamente otro host lo declara | `origin` |
| `unknown` | Nadie lo atiende, o hay conflicto | nada |

Recibe **un dominio**; con `@` o sin forma de dominio, `400`. No hay forma de preguntar por una casilla. Un `status` desconocido se trata como `unknown`. Lo que revela: que un dominio usa este Muu y por qué puerta (D-S3).

**`muuctl discovery print-dns <dominio>`** imprime, para la puerta que atiende ese dominio:
```
; JMAP — RFC 8620 §2.2
_jmap._tcp.example.com.   3600 IN SRV 0 1 443 mail.example.com.

; Si example.com tiene servidor web, redirigir:
;   https://example.com/.well-known/jmap  ->  https://mail.example.com/.well-known/jmap
```
Sin vínculo para ese dominio, lo dice y sale con error. No consulta DNS ni escribe nada.

### 5.19 App passwords: qué se puede saber y qué se hace (spike V-4)

**El problema** (T16). Mailcow prueba primero las app passwords, así que un LOGIN de IMAP correcto no dice con qué se entró. Como la sesión de Muu se mueve con la credencial sellada (H4), una app password **solo-IMAP** filtrada daría una sesión que envía por SMTP y crea filtros de reenvío, y que seguiría viva después de que el administrador borre esa app password.

**V-4, hecho sobre el código de `mailcow/mailcow-dockerized`** (rama `master` del 2026-12-23; `functions.auth.inc.php`, `functions.app_passwd.inc.php` y `data/conf/dovecot/auth/mailcowauth.php` son idénticos byte a byte en el tag `2026-12a`):

| Pregunta | Respuesta | Dónde |
|---|---|---|
| ¿El registro de últimos ingresos dice con qué se entró? | Sí guarda el id de la app password (0 si fue la contraseña de la casilla), y `get/last-login/<casilla>` lo devuelve. **Pero no sirve para decidir.** | `functions.inc.php` `set_sasl_log`, `last_login`; `json_api.php` |
| ¿Por qué no sirve? | (a) La fila es una por (servicio, IP, usuario) y se **reemplaza**: las conexiones de sync de Muu a esa misma casilla, desde la misma IP y por IMAP, la pisan en cualquier momento. (b) Dovecot cachea 5 min los LOGIN correctos por (servicio, usuario, contraseña): un LOGIN servido desde la caché **no llama a Mailcow y no escribe la fila**. | `init_db.inc.php` (clave primaria de `sasl_log`); `dovecot.conf` (`auth_cache_ttl = 300s`, `cache_key=%s:%u:%w`) |
| ¿Se puede forzar una lectura falsa? | Sí. El atacante entra con la app password (la fila la delata, Muu rechaza). El dueño entra a la web con su contraseña (la fila pasa a 0). El atacante repite dentro de los 5 min: su LOGIN sale de la caché, la fila sigue en 0, y parecería la contraseña de la casilla. | razonamiento sobre lo anterior |
| ¿Hay otro camino? | **Sí, determinístico.** `get/app-passwd/all/<casilla>` devuelve cada app password **con su hash**, sus protocolos y si está activa. Muu ya lo lee y ya guarda el hash fuera de todo campo exportado (H19). Comparar el secreto tipeado contra esos hashes no tiene carrera ni depende de registros. | `functions.app_passwd.inc.php` (`details` hace `SELECT *`); `json_api.php` |
| ¿Y la contraseña de la casilla, se puede probar en positivo? | No. La API no devuelve su hash, y no hay protocolo que acepte solo la contraseña de la casilla. | `functions.mailbox.inc.php` (`mailbox_details`) |
| ¿Qué pasa con 2FA? | Con 2FA activo, Mailcow **niega** por IMAP la contraseña de la casilla ("TFA accounts use app passwords in mail clients"). Esas casillas solo entran con app password. | `functions.auth.inc.php` `user_login`, caso `mailcow` |
| ¿Y con proveedor de identidad? | LDAP, y Keycloak con el flujo de contraseña de correo: entran con esa contraseña. OIDC genérico: no hay contraseña para IMAP, solo app passwords. | ídem, casos `ldap` y `keycloak` |
| ¿Borrar una app password vacía la caché de Dovecot? | No encontré que lo haga. Una app password borrada puede seguir entrando por IMAP hasta 5 min si alguien la usó por IMAP en los 5 min previos. | búsqueda en `functions.app_passwd.inc.php` |

Todo esto es lectura de código, no una prueba contra un Mailcow en marcha. **V-4b** (S0) lo confirma en vivo: que una clave **de solo lectura** recibe el hash en `get/app-passwd/all/<casilla>`, en las versiones soportadas, y los esquemas de hash en uso.

**El clasificador** (`internal/authn`), después de un LOGIN correcto:
1. **Lista las app passwords de la casilla contra la API, sin caché.** Al ingresar (página, y Basic en caché fría) la lista es siempre fresca: con una lista de hace minutos, una app password recién creada no figuraría y pasaría por contraseña de la casilla, que es justo lo que hace una persona con 2FA siguiendo la ayuda de la página. La caché de 5 min es **solo** para la comprobación del refresco. El canje del código vuelve a comprobar que la app password de una sesión atada sigue activa.
2. Compara el secreto tipeado con cada hash (bcrypt por defecto; SSHA/SSHA256/SSHA512 con stdlib). **Costo acotado:** más de 50 app passwords ⇒ `unverifiable`; las comparaciones corren bajo un semáforo global de 2; la clasificación se coalesce con el LOGIN (una por credencial en vuelo) y su resultado se recuerda 60 s por `HMAC(secreto)`. Y los ingresos **correctos** en `/oauth/authorize` tienen su propio límite: 10 cada 10 minutos por cuenta y 30 por IP (hoy un ingreso correcto no está limitado, y con la contraseña de la casilla se hacen todas las comparaciones: quien tenga una credencial válida podría gastar segundos de CPU por pedido, en el mismo proceso que sirve el correo).
3. **Coincide con una** ⇒ `app_password`, con su id, protocolos y estado. **No coincide con ninguna** ⇒ `mailbox_password`. **No se pudo listar, hay más de 50, o hay un hash de un esquema que Muu no sabe verificar** ⇒ `unverifiable`.
4. **Memoria de lo ya visto, durable.** Cada vez que un secreto se clasifica como app password, Muu guarda `HMAC(Derive("signin-seen-v1"), cuenta ‖ secreto)` con la fecha, en una tabla propia (`signin_seen`, migración 0017), y **renueva la fecha en cada intento posterior** con ese secreto. Durante `MUU_SIGNIN_SEEN_TTL` (30 días) un secreto recordado se trata como app password **aunque ya no figure en la lista**. Sobrevive a un reinicio. Una copia de la base sin la master key no permite probar secretos contra esa tabla.
   *Por qué durable y renovada:* una app password recién borrada sigue entrando por IMAP hasta 5 min por la caché de Dovecot y ya no aparece listada. Con una memoria corta (la v2 decía 15 min, en RAM), alguien que mantuviera caliente la caché y probara el ingreso cada 15 min y un poco acertaba esa ventana en alrededor de 1 de cada 6 revocaciones, justo cuando el administrador responde al incidente. Con 30 días renovables, cada intento vuelve a armar la memoria: para acertar hay que haber dejado pasar 30 días sin intentar, del orden de 1 en 17.000 por revocación.
5. **Sesión completa en observación.** Una sesión nacida como `mailbox_password` no ejerce `devices`, no puede emparejar ni pedir borrado de otros dispositivos hasta su **primer refresco exitoso ocurrido al menos 10 minutos después de nacer** (`trusted_at` en la fila; se evalúa en cada request, no al emitir el token). La observación **no detecta nada**: Muu no conserva el secreto y no puede repetir el LOGIN. Lo que hace es que, si la clasificación falló, la sesión no pueda en sus primeros minutos lo más dañino (echar y borrar los otros dispositivos, sembrar otro). No se adoptó la alternativa de retener el secreto sellado unos minutos para repetir el LOGIN pasada la caché: cerraría la ventana del todo, a cambio de guardar una contraseña, que es lo que ADR-001 §4 promete no hacer.

**Qué se concede.**

| Clasificación | Sesión de dispositivo |
|---|---|
| `mailbox_password` | **Completa**, tras la observación del punto 5. |
| `app_password`, activa y con IMAP, SMTP **y** Sieve | **Atada** (`muu_limited: true`): alcances `mail` y `push`, sin `devices`; no puede emparejar; access token de 15 min; guarda `app_password_id`. **En cada refresco** se vuelve a listar (caché de 5 min): si esa app password ya no existe, está inactiva o perdió un protocolo, la sesión se revoca (`app_password_revoked`). Si la API no contesta, el refresco sigue mientras la última comprobación exitosa tenga menos de `MUU_APP_PASSWORD_CHECK_GRACE` (6 h); después responde `503` (no revoca) hasta poder comprobar. |
| `app_password` sin alguno de los tres protocolos | **Ninguna** (`app_password_scope`). La sesión nunca puede más que el secreto con que se entró. |
| La credencial que Muu acuñó para sí | **Ninguna** (`app_password_scope`). |
| `unverifiable`, o instalación sin clave de la API | **Ninguna por defecto** (`unverifiable`). Con `MUU_OAUTH_UNVERIFIED_SIGNIN=limited` (D-S8): sesión `authn = unverified` con los límites de la atada **y techo absoluto de 7 días**. |

**Qué significa para cada casilla.**
- **Sin 2FA, contraseña en Mailcow:** entra con su contraseña, sesión completa. Si escribe una app password, sesión atada.
- **Con 2FA de Mailcow:** su contraseña no funciona por IMAP. Entra con una app password que tenga correo, envío y filtros: sesión atada. La página lo explica bajo "¿Necesitás ayuda?". Una app password de solo-IMAP no le sirve: tiene que crear otra.
- **LDAP o Keycloak con contraseña de correo:** sesión completa. Mailcow no registra sus cambios de contraseña: no hay cierre automático por cambio (§5.13).
- **OIDC genérico:** igual que 2FA, por app password.
- **Instalación sin clave de la API (modo manual):** no hay ingreso de app salvo que el operador active el modo limitado (D-S8).

**Lo que queda.**
- **La ventana de 5 min no se cierra; se vuelve muy difícil de acertar.** Una app password borrada hace menos de 5 min, usada por IMAP en los 5 min previos, y con la que **nadie intentó entrar a Muu en los últimos 30 días**, pasa como contraseña de la casilla y da una sesión completa (en observación sus primeros 10 min). El caso realista que queda: alguien que tiene la app password, nunca la probó en Muu, y la prueba por primera vez dentro de esos 5 minutos sin saber que existen.
- Rotar la clave primaria de la master key cambia la clave derivada y **vacía de hecho la memoria** (los registros viejos dejan de coincidir). Tras una rotación, la protección vuelve a ser la de una instalación nueva hasta que los secretos se vean otra vez.
- Una sesión atada tarda hasta 15 min en cerrarse tras el borrado de su app password (por IMAP son hasta 5); **con la API de Mailcow caída, hasta 6 h**.
- Una sesión completa abierta con la contraseña de la casilla **no** se cierra al borrar una app password: no tiene relación con ninguna.
- Por Basic la misma ventana existe, pero sin persistencia: a los 10 min la caché de Muu vence y el LOGIN ya falla.

**La credencial sellada.** Si deja de servir, decide el diagnóstico existente (ciclo de credenciales §4.3): `revoked` cierra las sesiones (H9); el resto no. Rotar la master key no desloguea: `muuctl key rotate` pasa a re-sellar `sessions.rt_key_sealed`; los `client_id` se renuevan solos (§5.3) y las páginas de ingreso abiertas en ese momento vencen.

### 5.20 Lo que la app debe cumplir (M5 lo hereda)

1. Guardar el refresh token nuevo **antes** de usar el access token nuevo. Un solo refresco en vuelo por sesión, **en un solo proceso**. Ante red caída, timeout o 5xx, reintentar con el mismo token; descartarlo solo ante `invalid_grant` o `invalid_client` (perfil §6.4).
2. Clave DPoP P-256 en Secure Enclave / StrongBox, no exportable, una por ingreso; si no hay hardware, en el almacén del sistema, declarándolo.
3. Solo la hoja del sistema. En iOS, **sesión de navegador efímera** (`prefersEphemeralWebBrowserSession`): la página no necesita cookies persistentes, se evita el cartel de permiso del sistema y no se comparte estado con Safari.
4. Verificar `state` e `iss`; nunca mandar un token a un origen distinto del emisor (perfil §7.1).
5. Ante `sessionRevoked` con `wipe: true`, sobre TLS válido del host del ingreso: borrar base local, claves y adjuntos de ese ingreso, y recién entonces decirlo.
6. No mandar la parte local de la dirección al descubrimiento.
7. Tratar todo código desconocido como `unknown`.
8. Las consultas SRV y TXT necesitan un módulo nativo o DNS sobre HTTPS (que le revela el dominio a un tercero). M5 decide.
9. **Tras 90 días sin un contacto exitoso con el servidor, bloquear lo local de ese ingreso hasta volver a ingresar.** Cubre al teléfono que estuvo apagado más que la lápida.
10. Mostrar `muu_login` antes de guardar una cuenta agregada por QR (§5.17).

### 5.21 El ingreso Basic de la web tiene hoy el mismo problema

**Qué pasa hoy.** El ingreso de la web acepta lo que Dovecot acepte (H1, H2). Una app password **solo-IMAP** filtrada, tipeada en el login de la web, da JMAP completo sobre la credencial de Muu (H4): **enviar** por SMTP, crear un **filtro de reenvío**, y administrar la marca si esa casilla es administradora. No hay persistencia (Basic revalida cada 10 min; borrar la app password corta en ≤ 15 min), pero la escalada existe hoy, sin M1.

**El arreglo más chico que es seguro.** En `Authenticator.Authenticate`, en el camino de caché fría, después del LOGIN correcto y antes de guardar en caché (`auth.go:246-265`):
1. Clasificar el secreto con el mismo clasificador de §5.19 (lista fresca, memoria durable, costo acotado). El resultado se guarda junto a la entrada de caché; no se clasifica en cada request.
2. `app_password` sin IMAP, SMTP y Sieve, o inactiva ⇒ `403` con `code: appPasswordScope`. La PWA muestra "Esa contraseña de aplicación no alcanza…".
3. `app_password` con los tres ⇒ entra con alcance `mail` solamente: sin `devices`, sin `brand-admin`, sin emparejar. Como E2 se despliega antes de que existan los alcances (S1), en E2 esto es **una marca en `Identity`** (`MailOnly`) que consultan `brandAdminRoute` y, cuando existan, las rutas de dispositivos y de emparejamiento; S1 la reemplaza por el conjunto de alcances.
4. `mailbox_password` ⇒ como hoy.
5. `unverifiable` o sin clave de la API ⇒ **como hoy** (no se puede cerrar la web a instalaciones en modo manual), salvo emparejar por QR, que exige `mailbox_password`. Queda escrito en `deploy/README.md` como riesgo del modo manual.

**Tamaño:** 3,5 días, con el clasificador, su tabla de memoria y sus límites (rebanada E2). Es desplegable sola, antes que cualquier otra cosa de M1, y M1 la necesita igual. **Qué cambia para alguien:** quien hoy entra a la web con una app password de solo-IMAP deja de poder; tiene que usar su contraseña o crear una app password con los tres accesos. En el piloto hay que avisarlo antes (el ciclo de credenciales §5 ya previó que algunas personas entran así).

## 6. Cable

### 6.1 De punta a punta

```
1. GET  https://mail.example.com/oauth/discovery?domain=example.com         → status: here
2. GET  https://mail.example.com/.well-known/oauth-authorization-server
3. POST https://mail.example.com/oauth/register                             → client_id
4. (hoja del sistema)
   GET  https://mail.example.com/oauth/authorize?response_type=code&client_id=mc1_AQ3f…
        &redirect_uri=com.example.muu%3A%2Foauth%2Fcallback&scope=urn%3Aietf%3Aparams%3Aoauth%3Ascope%3Amail%20…
        &code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256
        &resource=https%3A%2F%2Fmail.example.com%2F.well-known%2Fjmap&state=xK2…&login_hint=ana%40example.com
        &dpop_jkt=NzbLsXh8uDCcd-6MNwXF4W_7noWXFZAfHkxZsRGC9Xs&device_name=Pixel&device_platform=android
   POST https://mail.example.com/oauth/authorize   (formulario)
   303  Location: com.example.muu:/oauth/callback?code=Qm9…&state=xK2…&iss=https%3A%2F%2Fmail.example.com
5. POST https://mail.example.com/oauth/token  (sin nonce)   → 400 use_dpop_nonce + DPoP-Nonce
   POST https://mail.example.com/oauth/token  (con nonce)   → tokens (§5.7)
6. GET  https://mail.example.com/.well-known/jmap   Authorization: DPoP mat1_…   DPoP: <prueba con ath>
```

Refresco:
```http
POST /oauth/token
DPoP: <prueba con la misma clave>

grant_type=refresh_token&refresh_token=mrt1_AAEC…&client_id=mc1_AQ3f…
```
```json
{"token_type":"DPoP","access_token":"mat1_Lp4R…","expires_in":3600,"refresh_token":"mrt1_AAED…",
 "scope":"urn:ietf:params:oauth:scope:mail https://github.com/GrupoNU/muu/ns/scope/devices https://github.com/GrupoNU/muu/ns/scope/push"}
```

La app cierra su sesión: `POST /oauth/revoke` con `token=mrt1_…&token_type_hint=refresh_token&client_id=…` → 200, siempre.

### 6.2 Reglas de los códigos (A-M8)

- Todo estado viaja como **código estable**. Los textos son para logs.
- Los endpoints OAuth usan el `error` del estándar más `muu_code` (snake_case). Los recursos usan `problem+json` con `code` (camelCase, como `notProvisioned`, `wrongHost`).
- Un código nunca cambia de significado. Se agregan códigos sin aviso: el cliente trata el que no conoce como `unknown` y se guía por el status y por `error`.
- Booleanos ausentes valen `false`.

### 6.3 Tabla de códigos

**Endpoints OAuth.** Status `400` salvo donde se indica.

| `error` | `muu_code` | Significado | Qué hace la app |
|---|---|---|---|
| `invalid_request` | `malformed` | Falta, sobra o se repite un parámetro | Reportar |
| `invalid_client` | `client_unknown` | El `client_id` no abre (clave rotada, dañado) | Registrarse de nuevo y reintentar |
| `invalid_redirect_uri` | `redirect_not_allowed` | Redirect fuera del perfil | Reportar |
| `invalid_client_metadata` | `metadata_invalid` / `dpop_required` | Registro incompleto o sin DPoP | Reportar |
| `invalid_grant` | `code_invalid` | Código inexistente, vencido, usado, o que no coincide (una sola respuesta) | Empezar de nuevo |
| `invalid_grant` | `token_invalid` | Refresh token irreconocible | Pedir ingreso |
| `invalid_grant` | `refresh_reuse` | La sesión se cerró por seguridad | Pedir ingreso |
| `invalid_grant` | `session_revoked` | Con `muu_reason` y `muu_wipe` | §5.14 |
| `invalid_grant` | `session_expired` | Inactividad o techo | Pedir ingreso |
| `invalid_grant` | `account_unavailable` | Con `muu_reason`: `suspended`, `disabled`, `deleting`, `not_provisioned`, `wrong_host`, `credential_revoked` | Mostrar el motivo; no borrar |
| `invalid_dpop_proof` | `dpop_invalid` | La prueba no verifica | Regenerar |
| `invalid_dpop_proof` | `dpop_key_mismatch` | Otra clave que la de la sesión | Pedir ingreso |
| `invalid_dpop_proof` | `clock_skew` | Reloj muy corrido | "Revisá la fecha y la hora" |
| `use_dpop_nonce` | — | Falta el nonce o venció | Reintentar con `DPoP-Nonce` |
| `invalid_scope` | `scope_not_granted` | | Reportar |
| `invalid_target` | `resource_not_here` | `resource` no es el de este host | Reportar |
| `unsupported_grant_type` | — | | |
| `authorization_pending`, `slow_down` | — | QR | Seguir consultando / +5 s |
| `access_denied` | `pairing_denied` | QR: número equivocado o doble reclamo | Ofrecer reintentar |
| `expired_token` | `pairing_expired` | QR: pasaron los 120 s | Idem |
| `rate_limited` (**429**) | `rate_limited` | Con `Retry-After` | Esperar |
| `temporarily_unavailable` (**503**) | `backend_unavailable` / `verification_unavailable` | Store, Dovecot o la API de Mailcow no contestan | Reintentar con backoff; **no** descartar tokens |

**Redirect de autorización** (`error` en la query, con `iss` y `state`): `access_denied`, `invalid_request`, `invalid_scope`, `invalid_target`, `server_error`, `temporarily_unavailable`.

**Recursos** (`application/problem+json`):

| HTTP | `code` | Significado | Qué hace la app |
|---|---|---|---|
| 401 | `tokenExpired` | Access token vencido | Refrescar |
| 401 | `tokenInvalid` | Irreconocible, de otro kind, o con una prueba de otra clave | Refrescar una vez; si falla, pedir ingreso |
| 401 | `sessionRevoked` | Con `reason` y `wipe` | §5.14 |
| 401 | `dpopNonce` | `WWW-Authenticate: DPoP error="use_dpop_nonce"` | Reintentar con el nonce |
| 401 | `dpopInvalid` | La prueba no verifica o falta | Regenerar |
| 403 | `insufficientScope` | | Ocultar la función |
| 403 | `appPasswordScope` | Basic con una app password que no alcanza (§5.21) | Explicar |
| 403 | `suspended`, `disabled`, `notProvisioned`, `wrongHost` | Los de hoy | Mostrar el motivo |
| 429 | `rateLimited` | Con `Retry-After` | Esperar |

**Razones de revocación** (`reason` / `muu_reason` / `revoked_reason` / `DeviceRevoked.Reason`): `user_revoked`, `user_signed_out`, `admin_revoked`, `account_suspended`, `account_deleted`, `account_disabled`, `credential_revoked`, `password_changed`, `app_password_revoked`, `refresh_reuse`, `code_reuse`, `idle_expired`, `max_lifetime`; cualquier otra se trata como `unknown`. "Borrado remoto" **no es una razón**: es `wipe = true`.

**Página de ingreso** (`data-code`): `invalid_credentials`, `rate_limited`, `backend_unavailable`, `app_password_scope`, `unverifiable`, `suspended`, `disabled`, `deleting`, `credential_revoked`, `wrong_host`, `too_many_devices`, `expired`, `client_invalid`.

## 7. Contrato con M2

M2 (push) depende de M1 exactamente en esto. Es el mismo texto que resuelve §12 de [L2-push](L2-push.md).

**1. El id de dispositivo.**
- `sessions.public_id` de una fila `kind = device`: `dv_` + 22 caracteres base64url. Opaco, sin relación con el hardware.
- **Estable** toda la vida de la sesión (no cambia al refrescar). **Único para siempre.** Volver a ingresar en el mismo teléfono crea otra sesión con otro id.
- Solo se le muestra a su dueño.
- No es el `deviceClientId` de RFC 8620 §7.2 (lo elige el cliente).
- Clave foránea de M2: `push_subscriptions.session_id` → `sessions.id` con `ON DELETE CASCADE`. **El cascade no alcanza**: una sesión revocada sigue existiendo como lápida. M2 actúa por el hook.

**2. Ciclo de vida.**

| Momento | Estado | Qué puede suponer M2 |
|---|---|---|
| Canje del código o emparejamiento aprobado | `active` | Existe la fila |
| Refrescos | `active` | Mismo id |
| Revocación | lápida | Se llama al hook |
| Inactividad o techo | `expired` | El barrido lo detecta en ≤ 5 min y llama al hook con `idle_expired` o `max_lifetime` |
| Purga | la fila desaparece | **Nunca antes de que `hook_done_at` tenga valor** |

**3. El hook.**
```go
// package session
type DeviceRevoked struct {
    Device    DeviceID  // public_id
    SessionID int64     // sessions.id
    AccountID int64     // principal; 0 si la cuenta ya no existe
    Kind      string    // "device" | "delegated" | "browser"
    Reason    string    // código de §6.3; M2 tolera los que no conoce
    Wipe      bool
    At        time.Time
}
type RevocationHook interface {
    DeviceRevoked(ctx context.Context, ev DeviceRevoked) error
}
```
- Se llama **después** del commit de la revocación, **al menos una vez**, una vez por sesión. Idempotente.
- Si devuelve error o `muud` cae antes, el barrido reintenta hasta que devuelva nil; M1 lo anota en `hook_done_at`. **Una lápida no se purga mientras `hook_done_at` sea NULL.**
- **Sin hook** (M2 no está, o el push está apagado), la implementación es nula y `hook_done_at` se marca de inmediato: las lápidas no quedan retenidas.
- **El hook no envía nada.** Marca las suscripciones de esa sesión como en cierre, encola lo que quiera y devuelve nil de inmediato (M1 le da 5 s).
- El aviso final `session.revoked` es de M2 y es la **única excepción** a "no se envía a una sesión cerrada": M2 lo manda solo si `Wipe == true` o `Reason` es `user_revoked` o `admin_revoked` (nunca con `user_signed_out`), y destruye la suscripción al aceptarse el envío o a los 5 s. Es un indicio: la app borra solo cuando el servidor le responde la señal de §5.14, que M1 garantiza.
- **El vocabulario de razones es el de §6.3.** No existen `user`, `remote_wipe`, `reuse_detected` ni `expired`.

**4. Lo que M2 puede leer.**
```go
session.FromContext(ctx) (*Info, bool)   // nil para Basic
// Info: ID DeviceID · SessionID int64 · Kind · PrincipalAccountID int64 · Host string
//       Platform string (no verificado) · HasScope(string) bool · Accounts() []int64

ActiveDevice(ctx, sessionID int64) (bool, error)
DevicesOfAccount(ctx, accountID int64) ([]Info, error)
```
- **`ActiveDevice` calcula "viva" en el momento**: no revocada **y** dentro de su inactividad y de su techo. No depende del barrido. **No mira `sessions.expires_at`**, que es el vencimiento del access token.
- **`Accounts()`** da las cuentas alcanzables (hoy, una). No hay evento de "cambió el conjunto": M2 valida las claves de sus mapas al crear y **vuelve a comprobar al enviar**.
- No se expone ningún vencimiento de la sesión: el `expires` de una suscripción no se deriva de ella; la inactividad y el techo llegan por el hook.
- Una suscripción creada bajo una sesión de dispositivo pertenece a ese dispositivo.

**5. Alcance.** `https://github.com/GrupoNU/muu/ns/scope/push`. La tabla método → alcance de §5.11 pone `PushSubscription/get` y `/set` detrás de él, y **gana** sobre el mapa de capabilities. Sin el alcance: `forbidden`, y la sesión no anuncia ni `…/ns/push` ni `webpush-vapid`.

**6. Avisos que M1 encola.** `device.added`, a las demás sesiones de dispositivo del ingreso al crear una (§5.16): `session.NoticeSink.Enqueue(ctx, accountID, exceptSessionID, kind, data)`, que M2 implementa. M1 la llama **después** del commit de la sesión; es de mejor esfuerzo y su error se registra y no afecta al ingreso. El aviso por correo sí nace en la transacción (`notice_state = 'pending'`). Con el push apagado la implementación es nula. M2 lo reserva en `noticeKinds`.

**7. Topes.** El tope de suscripciones por cuenta de M2 se deriva de `2 × MUU_DEVICE_SESSIONS_PER_ACCOUNT`.

**8. Migraciones, claves y paso previo.** `0017` = `signin_seen` (E2); `0018` = `sessions` (S1); M2 = `0019` en adelante. `muuctl key rotate` re-sella lo de las dos. **Paso previo compartido (P0):** antes de que cualquiera de las dos épicas toque sesiones, se aterriza el paquete `session` con `Info`, `FromContext`, `ActiveDevice`, `DevicesOfAccount`, `RevocationHook`, `DeviceRevoked` y `NoticeSink` como interfaces con implementaciones nulas, para que M1 y M2 avancen en paralelo contra el mismo contrato.

**9. Para después de la primera versión.**
- `SubscriptionSummary(sessionID)`: interfaz opcional de M2 hacia M1 para mostrar el estado de los avisos en "Tus dispositivos". No está en la primera versión.
- Lectura de un correo desde la extensión de notificaciones de iOS: **con un token propio y mínimo de M2, no con la sesión DPoP** (compartir la clave con la extensión la debilita, y dos procesos refrescando rompen §5.20-1). En la primera versión, con la política sin contenido, el aviso es genérico.

**10. Lo que M1 no promete.** Que el dispositivo esté alcanzable; que `Platform` o el nombre sean ciertos; el orden entre el hook y el momento en que el teléfono se entera.

## 8. Migración de lo existente

- **0017** (con E2) crea `signin_seen` (cuenta con cascade, HMAC, primera y última vez; purga de lo más viejo que el TTL). **0018** (con S1) corre al arrancar. Renombra la tabla, agrega columnas, rellena `public_id` (`ss_…`), `kind = 'delegated'`, `scopes = {mail}`, `authn = 'delegated'`; relaja `issuer` y `absolute_expires_at`; cambia la FK a `SET NULL`; crea `oauth_codes`.
- **Las sesiones delegadas vivas siguen vivas** (test con una fila real). Pierden el acceso a las rutas de marca (§5.11): va al registro de cambios del contrato de cuentas.
- **Los usuarios de Basic** notan una sola cosa, y solo con E2: una app password de solo-IMAP deja de servir para entrar a la web (§5.21).
- **`account_audit`** gana acciones `session.*` y `pairing.*`; la dirección se copia en la fila.
- **Vuelta atrás:** el `Down` **borra primero las filas `kind <> 'delegated'`** (si no, no puede restaurar `issuer NOT NULL`), después deshace columnas y renombre. Los teléfonos vuelven a ingresar; las delegadas sobreviven.
- **Orden de despliegue:** la web (service worker con los prefijos nuevos) **antes** de publicar la app (§5.1).
- **Documentación:** `deploy/README.md` gana "Apps en el teléfono" (qué se abre, DNS, cómo apagar cada cosa, **la desviación del perfil por DPoP**, el riesgo del modo manual) y la tabla de §9; `SECURITY.md` nombra la superficie nueva.

## 9. Configuración

| Variable | Defecto | Qué hace |
|---|---|---|
| `MUU_OAUTH` | `1` | `0`: todo contesta el 404 genérico |
| `MUU_OAUTH_HOSTS` | vacío | Hosts emisores además de los declarados por una marca y el de `MUU_JMAP_EXTERNAL_URL` |
| `MUU_OAUTH_UNVERIFIED_SIGNIN` | `refuse` | `limited`: sesiones atadas con techo de 7 días cuando no se puede clasificar el secreto (D-S8) |
| `MUU_OAUTH_ACCESS_TTL` | `1h` | Entre `10m` y `24h`. Las sesiones atadas usan `15m` |
| `MUU_SIGNIN_SEEN_TTL` | `720h` (30 d) | Memoria de secretos clasificados como app password (§5.19-4). Mínimo `24h` |
| `MUU_APP_PASSWORD_CHECK_GRACE` | `6h` | Cuánto refresca una sesión atada sin poder comprobar su app password |
| `MUU_DEVICE_SESSION_IDLE` | `2160h` | Mínimo `720h` |
| `MUU_DEVICE_SESSION_MAX` | `0` | Techo absoluto |
| `MUU_DEVICE_SESSIONS_PER_ACCOUNT` | `20` | |
| `MUU_OAUTH_FAILURE_FLOOR` | `3s` | |
| `MUU_OAUTH_ALLOW_HTTP` | `0` | Solo desarrollo |
| `MUU_DISCOVERY` | `1` | |
| `MUU_NEW_DEVICE_NOTICE` | `1` | |
| `MUU_SESSIONS_REVOKE_ON_PASSWORD_CHANGE` | `1` | Requiere clave de la API |
| `MUU_SESSIONS_RECORD_IP` | `1` | |
| `MUU_SESSION_TOMBSTONE` | `720h` | §5.14 |
| `MUU_PAIRING` | `1` | Con la rebanada del QR |

Un valor fuera de rango detiene el arranque nombrando la variable. Al arrancar, una línea dice: hosts emisores, si hay clasificador (clave de la API) y qué pasa sin él.

## 10. Métricas y auditoría

Sin dependencias nuevas. Etiquetas de conjunto cerrado; constantes pinneadas por test contra `internal/metrics`.

| Métrica | Etiquetas |
|---|---|
| `muu_oauth_authorize_total` | `result` = ok, invalid_credentials, rate_limited, account, app_password, unverifiable, client_invalid, backend |
| `muu_oauth_authorize_floor_exceeded_total` | — |
| `muu_oauth_token_total` | `grant` = code, refresh, pairing · `result` = ok, retry, invalid, reuse, revoked, dpop, backend |
| `muu_oauth_refresh_retry_total` | — (cada R2) |
| `muu_oauth_refresh_reuse_total` | `rule` = r4, r6 (alertable) |
| `muu_dpop_proof_total` | `where`, `result` = ok, nonce, replay, invalid, key_mismatch, skew |
| `muu_signin_classification_total` | `where` = authorize, basic · `result` = mailbox_password, app_password, app_password_scope, unverifiable, remembered, rate_limited |
| `muu_sessions_active` | `kind` (reemplaza `store/delegated.go:136`) |
| `muu_sessions_revoked_total` | `kind`, `reason` |
| `muu_session_hook_pending` | — |
| `muu_session_credential_check_total` | `what` = password, app_password · `result` = unchanged, changed, unknown |
| `muu_eventsource_closed_total` | `reason` = revoked, suspended, token_voided |
| `muu_pairing_total`, `muu_discovery_total`, `muu_new_device_notice_total` | `result` / `status` |

**Auditoría** (`account_audit`): `session.create` (kind, authn, id público, app), `session.revoke` (razón, wipe, actor), `session.reuse_detected`, `signin.app_password_refused`, `pairing.approve`, `pairing.deny`. Nunca tokens, códigos, contraseñas, hashes ni pruebas. Logs: nunca la query (`middleware.go:97-99`), nunca el cuerpo de `/oauth/*`.

**`muuctl`:** `session list [-account a@d]`, `session revoke (-id dv_… | -account a@d) [-wipe]`, `discovery print-dns`.

## 11. Rebanadas

Ordenadas para que **una app ingrese de verdad lo antes posible**. "Mutación" = el cambio nombrado debe poner rojo el test nombrado, ejecutado de verdad neutralizando la línea sin romper la sintaxis.

| # | Rebanada | Días | Acumulado |
|---|---|---|---|
| S0 | Spikes en vivo | 3 | 3 |
| P0 | Paso previo compartido con M2: interfaces del paquete `session` | 0,5 | 3,5 |
| E1 | Cerrar streams SSE al revocar y al suspender (**desplegable sola**) | 2 | 5,5 |
| E2 | Clasificador de secreto, su memoria (0017) + arreglo de Basic (**desplegable sola**) | 3,5 | 9 |
| S1 | Tabla (0018), modelo de sesión con revocación mínima, alcances | 4 | 13 |
| S2 | Metadata, registro sellado, página de ingreso, código | 5 | 18 |
| S3 | Canje, DPoP, esquema DPoP en los recursos | 6 | **24 — primer ingreso real desde una app** |
| S4 | Rotación del refresh token | 4 | 28 |
| S5 | Revocación por sucesos, lápidas, hook, barrido, `muuctl` | 4,5 | 32,5 |
| S6 | API y pantalla de dispositivos, los dos avisos | 4 | 36,5 |
| S7 | Descubrimiento y `print-dns` | 1,5 | 38 |
| S8 | Gate | 4 | 42 |
| S9 | QR (independiente, al final) | 4 | 46 |

**46 días ≈ 9 semanas de una persona.** P0, E1 y E2 no dependen de nada más y pueden ir en paralelo con S0-S1; con S6-S7 también en paralelo, unas 7 semanas. Entre S3 y S4 la app ya ingresa pero su sesión dura lo que dura un access token: sirve para integrar M5, no para usuarios.

**P0 — Paso previo compartido.** El paquete `session` con las interfaces de §7 (puntos 3, 4 y 6) y sus implementaciones nulas, más un test que compila contra ellas desde `internal/push` y desde `internal/jmaphttp`. Sin migración. Lo hace quien llegue primero; las dos épicas parten de ese commit.

**S0 — Spikes.**
- **V-1:** `passwd_update` en un Mailcow real de las versiones soportadas, por los tres caminos. Si falla, A-S14 pasa a "no detecta".
- **V-2:** el `303` a esquema privado tras el formulario, con la CSP de §5.5, en `ASWebAuthenticationSession` (efímera), Auth Tab, Custom Tabs, y con **Safari**, Firefox y Samsung Internet. Plan B diseñado.
- **V-3:** prueba ES256 con clave de Secure Enclave y de StrongBox desde Expo, verificada en Go.
- **V-4b:** con una clave de **solo lectura**, `get/app-passwd/all/<casilla>` devuelve los hashes; esquemas en uso; el clasificador acierta con una app password, con la contraseña de la casilla, y con una casilla con 2FA. Si la clave de solo lectura no recibe hashes: el clasificador necesita la de escritura, y D-S8 pesa más.

**E1 — Streams SSE.**
1. **El token corto guarda la sesión que lo acuñó** (0 para Basic), y el stream la hereda. Hace falta acá y no en S5: la PWA abre el EventSource con un token en la query, y hoy ese token es solo de la cuenta (H10), así que el stream no sabría de qué sesión es.
2. Revocar una sesión delegada cierra **sus** streams y no los de otras sesiones de la cuenta; suspender o borrar la cuenta cierra todos (hoy ninguno, H11).
3. Un stream abierto con Basic se cierra al suspender.
- En S5 queda solo **revocar** los tokens cortos por sesión; el dato ya está.
- **Mutaciones:** no cerrar al suspender ⇒ `TestSuspendClosesEventSource` · cerrar los de toda la cuenta al revocar una sola sesión ⇒ `TestRevocationClosesOnlyThatSession` · acuñar el token sin la sesión ⇒ `TestShortTokenCarriesItsSession`.

**E2 — Clasificador y Basic.** Lleva la migración 0017.
1. Tabla de casos del clasificador: app password con cada esquema de hash, contraseña de la casilla, lista vacía, API caída, hash de esquema desconocido, 51 app passwords (`unverifiable`).
2. **Lista fresca:** una app password creada un instante antes de ingresar se clasifica como tal (doble de la API que cuenta las llamadas: el ingreso nunca usa la caché).
3. **Memoria durable:** un secreto visto como app password sigue siéndolo aunque ya no figure, también tras reiniciar; cada intento renueva la fecha; a los 30 días sin intentos se olvida; el hash de la tabla no coincide con una clave derivada distinta.
4. **Costo:** no más de 2 comparaciones a la vez; ingresos idénticos en vuelo comparten una clasificación; el límite de ingresos correctos por cuenta y por IP responde 429.
5. Basic: los cinco casos de §5.21; el resultado se cachea con la entrada; la marca `MailOnly` en `Identity` niega la administración de marca.
6. Parte por IP del presupuesto global (5 de 20), solo con proxies de confianza configurados.
7. El hash nunca sale del paquete (`TestAppPasswordHashNeverLeaves` sigue verde).
- **Mutaciones:** tratar `unverifiable` como `mailbox_password` ⇒ `TestUnverifiableSecretGetsNoFullSession` · clasificar al ingresar con la lista cacheada ⇒ `TestSignInListsAppPasswordsFresh` · no renovar la fecha en cada intento ⇒ `TestSeenSecretIsRefreshedOnEveryAttempt` · memoria en RAM ⇒ `TestSeenSecretSurvivesRestart` · no exigir los tres protocolos ⇒ `TestImapOnlyAppPasswordRefused` · quitar el semáforo ⇒ `TestClassifierConcurrencyIsBounded` · ignorar `MailOnly` en la ruta de marca ⇒ `TestBasicAppPasswordHasMailOnly`.

**S1 — Tabla, modelo, alcances.** Lleva la migración 0018. El modelo incluye la **revocación mínima** (marcar una fila revocada con su razón, y que el camino de autenticación la rechace), porque S3 la necesita para el segundo canje; los sucesos, el hook y el barrido son de S5. Reemplaza la marca `MailOnly` de E2 por el conjunto de alcances.
1. La migración conserva las sesiones delegadas vivas; el `Down` funciona con filas de dispositivo presentes.
2. La suite delegada pasa sin tocar sus aserciones de cable, salvo las rutas de marca.
3. Toda ruta autenticada declara alcance; pin. Tabla método → alcance con su pin.
4. Borrar una cuenta con una sesión viva funciona aunque la revocación previa haya fallado, y deja lápida.
5. `accountId` ajeno ⇒ `accountNotFound` con una sesión de dispositivo.
- **Mutaciones:** quitar el alcance de una ruta ⇒ el pin · comprobar alcance siempre verdadero ⇒ `TestScopedSessionDeniedByDefault` · FK en CASCADE ⇒ `TestTombstoneSurvivesAccountDelete` · revocar fuera de la transacción del borrado ⇒ `TestAccountDeleteWithLiveSession` · dar `devices` a una delegada ⇒ `TestDelegatedCannotManageDevices`.

**S2 — Metadata, registro, página, código.**
1. Metadata por host; emisor solo del conjunto cerrado; `Host` ajeno o con puerto ⇒ 404 genérico.
2. `resource` distinto del canónico ⇒ `invalid_target`; el mismo valor en PRM, autorización y canje.
3. El 401 de sesión trae los dos desafíos y el cliente de terceros de referencia sigue funcionando.
4. Registro: `client_id` abre y devuelve la metadata; alterado un byte, no abre; esquemas fuera de la gramática rechazados (tabla de casos con caracteres que romperían una cabecera).
5. Página: sin `<script>`; CSP exacta; texto aprobado; idéntica en bytes para dirección existente e inexistente; dos ingresos a la vez no se pisan.
6. Fallos: misma respuesta, mismo piso de tiempo, **mismo descuento de presupuesto** para casilla inexistente y contraseña incorrecta.
7. CSRF: sin cookie, cookie ajena, `txn` vencido, `Origin` ajeno ⇒ rechazado sin tocar Dovecot.
8. Cada fila de la tabla de §5.5 con su `data-code`.
9. Parámetro repetido ⇒ `invalid_request`.
10. Las tres listas de rutas coinciden; `/oauth/*` sin CORS aun con `MUU_JMAP_CORS_ORIGINS=*`; `MUU_OAUTH=0` ⇒ 404.
- **Mutaciones:** saltear el piso ⇒ `TestSignInFailuresShareTheFloor` · no descontar el presupuesto para la casilla inexistente ⇒ `TestUnprovisionedChargesGlobalBudget` · Dovecot antes que el store ⇒ `TestUnprovisionedNeverReachesDovecot` · redirect por prefijo ⇒ `TestRedirectExactMatch` · quitar el chequeo de cookie ⇒ `TestAuthorizeCSRF` · derivar el emisor de cualquier `Host` ⇒ `TestIssuerSetIsClosed`.

**S3 — Canje, DPoP, recursos. Hito: una app ingresa.**
1. Cada paso de §5.7 con su caso negativo (`alg` none/HS256/RS256, `jwk` privada, punto fuera de curva, firma ASN.1, `htm`/`htu` mal, `htu` con query, sin nonce, nonce viejo, `jti` repetido o fuera de largo, dos headers `DPoP`, `ath` mal, otra clave).
2. Vectores de RFC 7638; fuzzing del parser de pruebas.
3. Todo error del endpoint es 400 salvo 429 y 503.
4. Segundo canje: con prueba correcta revoca; sin ella no hace nada.
5. `Authorization: DPoP` solo resuelve filas `device`; `Bearer mds1_` solo `delegated`.
6. Sesión de un host presentada en otro ⇒ rechazada; las URLs del objeto de sesión usan el host de la sesión, también en una puerta genérica distinta de la configurada.
7. Sesión atada: 15 min, sin `devices`, `muu_limited`; el canje vuelve a comprobar que su app password sigue activa.
8. **Observación:** una sesión `mailbox_password` recién nacida recibe `insufficientScope` en las rutas de dispositivos; tras un refresco a los 10 min o más, las ejerce; un refresco antes de los 10 min no la saca de observación.
9. **Modo `limited`** (`MUU_OAUTH_UNVERIFIED_SIGNIN=limited`): un secreto `unverifiable` da una sesión `authn = unverified`, con `muu_limited`, sin `devices`, con techo absoluto de 7 días que ningún refresco extiende; con `refuse`, ninguna.
10. Un reinicio simulado invalida las pruebas anteriores.
- **Mutaciones:** saltear el `jti` ⇒ `TestProofReplayRefused` · esquema desde `X-Forwarded-Proto` ⇒ `TestHTUSchemeNeverFromHeader` · quitar la comparación de host ⇒ `TestSessionBoundToHost` · armar `apiUrl` con la URL configurada ⇒ `TestSessionURLsUseSessionHost` · quitar `ath` ⇒ `TestProofBoundToAccessToken` · revocar en un segundo canje sin prueba ⇒ `TestCodeReplayWithoutProofIsInert` · resolver cualquier kind por cualquier esquema ⇒ `TestSchemeSelectsKind` · conceder `devices` sin `trusted_at` ⇒ `TestNewFullSessionIsUnderObservation` · dejar que el refresco extienda el techo del modo limitado ⇒ `TestLimitedSessionHasHardCeiling`.

**S4 — Rotación.**
1. R0-R6, una prueba por regla y una por cada caso de red mala de §5.8.
2. Refrescos concurrentes (barrera): una sola generación avanza.
3. Fallo inyectado en cada paso: la sesión sigue usable con el token anterior.
4. `muuctl key rotate` re-sella `rt_key_sealed`; tras rotar, un `client_id` viejo da `invalid_client` y uno nuevo con la misma metadata refresca.
5. `/oauth/revoke`: vigente cierra; superado revoca; siempre 200.
- **Mutaciones:** en R2 emitir un token nuevo ⇒ `TestLostResponseReturnsSameRefreshToken` · confirmar con un token de la generación anterior ⇒ `TestOldAccessTokenDoesNotConfirm` · confirmar en un request fallido ⇒ `TestFailedRequestDoesNotConfirm` · no anular en R2 el token del R1 ⇒ `TestRetryVoidsTheUndeliveredAccessToken` · no contar la racha ⇒ `TestRepeatedRetriesRevoke` · DPoP antes que R4 ⇒ `TestSupersededRevokesBeforeProof` · revocar con `mac` inválido ⇒ `TestForgedTokenCannotRevoke` · quitar el `FOR UPDATE` ⇒ `TestConcurrentRefreshSingleGeneration`.

**S5 — Revocación por sucesos.**
1. Suspender, borrar, deshabilitar y el diagnóstico `revoked` cierran las sesiones de dispositivo con su razón.
2. Contraseña: marcador distinto ⇒ revoca esas; API caída ⇒ nada; sin clave ⇒ nada y se dice al arrancar.
3. Sesión atada: app password borrada, inactiva o sin un protocolo ⇒ revocada; API caída menos que la gracia (6 h) ⇒ refresca; más ⇒ 503 sin revocar.
4. Señal de §5.14 con `wipe`; `wipe_signaled_at` una vez; los tokens cortos de esa sesión se revocan (el dato viene de E1) y sus streams se cierran, los de otras no.
5. Hook después del commit, al menos una vez; reintento por barrido; `muud` muerto entre commit y hook. **Con el hook nulo, `hook_done_at` se marca de inmediato** y las lápidas se purgan a su tiempo.
6. Purga: nunca con `hook_done_at` NULL; nunca antes de la inactividad si `wipe` no se entregó.
7. `ActiveDevice` es falso para una sesión vencida por inactividad aunque el barrido no haya corrido.
- **Mutaciones:** quitar la llamada de `serverRevoker` (contra el cableado real de `cmd/muud`) ⇒ `TestSuspendRevokesDeviceSessions` · `hook_done_at` sin éxito ⇒ `TestHookRetriedUntilDone` · purgar con el hook pendiente ⇒ `TestTombstoneWaitsForHook` · revocar con la API caída ⇒ `TestCredentialChecksFailOpenThenPause` · tokens cortos por cuenta ⇒ `TestRevokedDeviceTokensDieOthersLive` · `ActiveDevice` leyendo `expires_at` ⇒ `TestLivenessIgnoresAccessTokenExpiry`.

**S6 — Dispositivos y avisos.**
1. La API lista solo las sesiones del ingreso; id ajeno ⇒ 404 genérico.
2. `wipe: true` sobre otro dispositivo: honrado desde la web con contraseña de la casilla; degradado a `false` desde un teléfono o con app password.
3. Pantalla: casilla marcada por defecto; "entregada" y "pendiente"; nombres hostiles como texto.
4. La sesión y el aviso por correo nacen en la misma transacción; el correo llega (Dovecot real); funciona en solo lectura. `device.added` se encola **después** del commit, no va a la sesión nueva, y **un `NoticeSink` que falla no impide el ingreso**.
5. Una sesión en observación no puede cerrar ni borrar otras.
- **Mutaciones:** filtrar por id sin filtrar por ingreso ⇒ `TestCannotRevokeAnotherLoginsDevice` · honrar `wipe` desde un teléfono ⇒ `TestPhoneCannotWipeOtherDevices` · crear la sesión sin `notice_state = pending` ⇒ `TestNewDeviceMailNoticeIsTransactional` · encolar `device.added` dentro de la transacción ⇒ `TestNoticeSinkFailureDoesNotBlockSignIn`.

**S7 — Descubrimiento.** Las tres respuestas con y sin vínculos, con conflicto y en host genérico; `@` ⇒ 400; apagado ⇒ 404; `print-dns` con salida exacta y error sin vínculo.
- **Mutaciones:** `here` donde otro host declara el dominio ⇒ `TestDiscoveryRespectsBinding` · aceptar una dirección ⇒ `TestDiscoveryRefusesMailboxes`.

**S8 — Gate.** Suite de conformidad citada cláusula por cláusula **solo para el perfil -08 y RFC 9449**, con cada `skip` y cada desviación (§2.2-9, §2.2-11) nombrados; el resto de los RFC queda cubierto por los criterios de S2-S4. `-race` limpio, lint 0. Segunda auditoría independiente. Hito de cierre en dispositivo real. Runbook `docs/runbooks/device-session-live-check.md`.

**S9 — QR.**
1. Solo Basic clasificado `mailbox_password` crea; app password, delegada y teléfono ⇒ 404; sin clasificador, no existe. (Basic no tiene observación: revalida contra Dovecot cada 10 min.)
2. Un uso; 120 s desde la creación; doble reclamo anula; número equivocado anula; "Crear otro código" funciona tras cada anulación.
3. El canje exige la clave del reclamo y el `code_verifier`.
4. Sesión `authn = pairing`, con `pw_marker`, avisos y tope.
- **Mutaciones:** crear desde una delegada ⇒ `TestDelegatedCannotPair` · crear con app password ⇒ `TestAppPasswordCannotPair` · aceptar el segundo reclamo ⇒ `TestDoubleClaimKillsPairing` · aprobar sin comparar ⇒ `TestApproveRequiresMatchCode` · renovar el plazo al reclamar ⇒ `TestPairingDeadlineIsFromCreation`.

## 12. Decisiones para los mantenedores

> **Respondidas el 2026-12-23, con la recomendación de cada una:** D-S2 (sí), D-S3 (sí, con interruptor), D-S4 (sí), D-S6 (90 días), D-S8 (no por defecto; el operador puede habilitarlo) y D-S9 (el arreglo de la web se despliega cuando esté probado, avisando antes a quien le afecte). D-S5 queda para después, como etapa propia. **Pendiente:** D-S1, hasta que el dominio del producto esté confirmado; los builds de desarrollo usan un identificador provisorio.
> Además: en una casilla **de solo lectura** se puede archivar, mover y borrar; lo único bloqueado es enviar. Conservar una casilla intacta sería una opción aparte, fuera de este alcance.

Resueltas en esta revisión por la dirección: DPoP siempre obligatorio (antes D-S7); el QR se queda, al final; los recortes de §4.

| # | Pregunta | Recomendación |
|---|---|---|
| **D-S1** | **¿Con qué dominio se identifica la app?** El identificador en las tiendas y la "dirección de vuelta" del ingreso se escriben con un dominio propio al revés. No se puede cambiar después de publicar. El mismo dominio fija la dirección del servicio de avisos, que también queda dentro de cada versión. | Usar el dominio del producto apenas esté confirmado, para las tres cosas. Bloquea la primera compilación de la app, no este trabajo. |
| **D-S2** | **Si alguien cambia la contraseña de su casilla, ¿se cierran sus teléfonos?** | **Sí.** Piden la contraseña nueva dentro de la hora. Solo en instalaciones que le dieron a Muu la clave de Mailcow. |
| **D-S3** | **¿Puede cualquiera preguntarle a un Muu "¿atendés el dominio X?"** Nunca por casillas. | **Sí**, con interruptor del operador. |
| **D-S4** | **¿Muu puede dejar un mensaje propio en la bandeja** cuando entra un teléfono nuevo? Los otros teléfonos reciben además un aviso directo. | **Sí**, por defecto. |
| **D-S5** | **¿La web cambia su ingreso en esta etapa?** | **Después**, como etapa propia. |
| **D-S6** | **¿Cuánto dura un teléfono sin usarse antes de pedir la contraseña?** | **90 días.** |
| **D-S8** | **Instalaciones que no le dieron a Muu la clave de Mailcow: ¿pueden usar la app?** Sin esa clave Muu no puede saber si alguien entró con su contraseña o con una "contraseña de aplicación" (que puede estar filtrada y debería poder menos). | **No por defecto**, con un mensaje claro para el operador; quien lo acepte a sabiendas puede activar sesiones que duran 7 días y no pueden administrar otros dispositivos. |
| **D-S9** | **¿Se avisa antes de cerrar la web a las contraseñas de aplicación que solo sirven para leer?** Hoy alguien puede entrar a la web con una de esas y, sin que nadie lo haya querido, enviar correo y crear reenvíos. El arreglo lo corta; quien hoy entra así deja de poder. | **Sí: desplegar el arreglo ya** (3,5 días, va primero), avisando antes a quienes administran casillas en el piloto. |

Para conocimiento: la épica son 46 días (§11), contra las 2-4 semanas del plan; el primer ingreso real de una app llega al día 24.

## 13. Fuentes verificadas

Recuperadas el 2026-12-23.

| Afirmación | Fuente | Estado |
|---|---|---|
| Perfil: redirects (§4.2); registro abierto (§4.1) y sin tabla permitido (§4.3, §4.5); PRM y metadata sin redirects (§2.1); metadata requerida (§3.2); `protected_resources` condicional (§3.3.1, §7.1); parámetros duplicados (§5.1); código ≥ 10 min (§5.5); errores de token siempre 400 (§6.2); rotación, mismo token en el reintento, superado ⇒ revocar todo antes de otros parámetros (§6.4); refresh "SHOULD NOT expire", access ≥ 10 min y recomendado ≥ 1 h (§6.5); reintentos repetidos ⇒ revocar, y "does not allow a server to require" DPoP (§9); alcances (§10.1.5) y tabla de capabilities (§10.3.1) | `draft-ietf-mailmaint-oauth-public-08`, 2026-11-18 | **Borrador de WG, Informational.** Leído por extractos dirigidos, no de corrido. `dpop_jkt` no está en el perfil: viene de RFC 9449 §10 |
| PACC: URL, TXT `_ua-auto-config` (`v=UAAC1; a=sha256; d=<base64>`), `protocols.jmap.url`, `authentication.oauth-public.issuer`, solo el dominio en la consulta | `draft-ietf-mailmaint-pacc-05`, 2026-12-02 | Borrador de WG. Muu no lo sirve; la app puede consultarlo |
| DPoP: `htu`, nonce, `use_dpop_nonce`, nonces distintos, refresh atado en clientes públicos, `dpop_jkt`, `ath`, desafío `DPoP` con `algs`, clave equivocada en un recurso = `invalid_token`, guardar `jti` es opcional | RFC 9449 §4.2-4.3, §5, §7.1-7.2, §8-§10, §11.1 | Verificado |
| PKCE obligatorio; rotación o token atado; redirect exacto; no redirigir a un URI no confiable | RFC 9700 §2.1.1, §2.2.2, §4.14.2, §2.1, §4.11.2 | Verificado |
| Agente externo; esquema privado; no aprobar sin interacción | RFC 8252 §5, §7.1, §7.2, §8.6 | Verificado |
| `iss` en respuestas y errores | RFC 9207 §2, §2.4 | Verificado |
| Rutas well-known; `resource_metadata` | RFC 8414 §3, §3.3 · RFC 9728 §3.1, §3.3, §5.1 | Verificado. La ruta `/.well-known/oauth-protected-resource/.well-known/jmap` sale de la regla de inserción; el RFC no trae ese ejemplo |
| SRV `_jmap._tcp`; Basic no recomendado; `deviceClientId` | RFC 8620 §2.2, §8.2, §7.2 | Verificado |
| Callback solo a la app que abrió la sesión; callback https desde iOS 17.4 | Apple, `ASWebAuthenticationSession` | Verificado |
| Dominios asociados en el entitlement | Apple, "Supporting associated domains" | Verificado; que la lista quede fija al firmar es inferencia |
| Secure Enclave: solo P-256 · StrongBox: ECDSA P-256 entre otros | Apple, Android Keystore | Verificado |
| Auth Tab: callback, Chrome 137+, cae a Custom Tabs; App Links en el manifest | Chrome, Android | Verificado |
| Mailcow: `passwd_update` en los tres caminos de cambio, solo `authsource = 'mailcow'` | `mailcow/mailcow-dockerized`, `master` | Verificado en código; en vivo: V-1 |
| Mailcow: orden app password → usuario; `sasl_log` (clave, reemplazo, id de app password); `last-login`; `app-passwd/all` con `SELECT *`; 2FA niega IMAP; ramas LDAP y Keycloak; caché de Dovecot de 300 s con la contraseña en la clave | ídem, `master` y tag `2026-12a` (los tres archivos de autenticación, idénticos) | Verificado en código; en vivo: V-4b. "No hay vaciado de caché al borrar": ausencia en una búsqueda, no una prueba |
| Flujos entre dispositivos: proximidad como mitigación más fuerte; phishing de sesión en sentido inverso | RFC 10027 (BCP 247), "Best Current Practice for Security of Cross-Device Flows", §6.1.1, §4.2 | Verificado por extractos |
| `form-action` se aplica a redirects en Chromium y Safari, no en Firefox | — | **No recuperado por mí**; tomado de la auditoría. Esquema privado en `form-action`: sin fuente primaria ⇒ V-2 |
| RFC 7591, 7009, 7636, 7638, 8628 §3.5, 6749 §4.1.2, 6750, 3986 §3.1 | — | Citados de memoria; la auditoría confirmó 6749 §4.1.2, 7009 §2.2, 7591 y 8628 §3.5 |

## 14. Ataque al propio diseño

Corregido en la v1 (sigue vigente): service worker, `form-action`, CORS en `/oauth/*`, delegada → QR, cascade contra la lápida, `sid` conocido no cierra sesiones, emisor desde un header, `jti` tras reinicio, código y `login_hint` en el log, oráculo por tiempo, tokens cortos y streams de un dispositivo revocado, motivo en el redirect, DPoP antes que el reuso.

Encontrado por la auditoría y corregido en la v2: ver §15.

Encontrado al rehacer el diseño para la v2:
1. **El registro de últimos ingresos de Mailcow, que parecía la forma natural de saber con qué se entró, se puede forzar** (§5.19). Se descartó a favor de comparar hashes.
2. **Aun con hashes queda la caché de Dovecot** para una app password recién borrada. La memoria de 15 min en RAM de la v2 **no cerraba el sondeo**, como mostró la segunda pasada; la v2.1 la hace durable y renovable.
3. **El arreglo de la auditoría para el ladrón invisible (contar reintentos) le dejaba 60 s de acceso por hora durante tres horas.** R2 ahora anula en el acto el token que nadie debía tener.
4. **Una sesión atada que falla cerrada ante una API caída habría deslogueado a todas las casillas con 2FA en cada mantenimiento de Mailcow.** Tiene una gracia (6 h en la v2.1) y después pausa, no revoca.
5. **`unverifiable` tratado como contraseña de la casilla habría sido el camino fácil y habría anulado todo §5.19**: es la primera mutación de E2.

**Lo que sigue débil:**
- **App impostora (T5).** Sin attestation, solo texto y avisos.
- **La contraseña es phisheable y la ve el borde.**
- **La clasificación depende de la clave de la API de Mailcow** y de que una clave de solo lectura reciba los hashes (V-4b). Sin eso, o no hay app, o hay sesiones de 7 días sin distinción (D-S8).
- **Ventana de 5 min** tras borrar una app password (§5.19): ya no se acierta sondeando, pero no está cerrada, y una rotación de la master key vacía la memoria que la protege. Hasta 15 min para que caiga una sesión atada, 6 h con la API de Mailcow caída.
- **La observación de 10 min no comprueba nada**: solo demora lo más dañino.
- **El ingreso de la web sin clave de la API queda como hoy** (§5.21-5).
- **Detección de cambio de contraseña:** un campo verificado solo en código, falla abierta, no existe con proveedor de identidad.
- **La página de ingreso comparte origen con la PWA.**
- **Android sin Auth Tab:** otra app puede hacer fallar un ingreso.
- **QR sin proximidad**, y con dos condiciones pendientes para la fase C.
- **T3:** hasta tres rotaciones de acceso paralelo cuando roban token y clave.
- **Tres respuestas perdidas seguidas cierran una sesión legítima** (R6). Aceptado.
- **Piso de tiempo:** con Dovecot lento la diferencia reaparece. Se mide.
- **Un solo proceso.**
- **El perfil es un borrador**, y Muu se aparta de él en dos puntos declarados.
- **"Borrado remoto" es una señal, no una garantía.**
- **Lo no leído:** el perfil, por extractos; lo de `form-action`, de segunda mano.

## 15. Qué cambió de la v1 a la v2

| Hallazgo | Resolución | Dónde |
|---|---|---|
| DS-01 app password ⇒ sesión completa | Spike V-4 hecho en código. Clasificador por hash; sesión atada; nada si no se puede comprobar; mismo problema en Basic con su arreglo | §5.19, §5.21, T16, A-S15, D-S8, D-S9 |
| DS-02 DPoP contra el perfil | Siempre obligatorio, sin modo opcional, desviación declarada | §2.2-9, A-S3 |
| DS-03 tres valores de recurso | Uno solo, por igualdad; sin `protected_resources` | §5.2, A-S22 |
| DS-04 H14 incompleto; emisor abierto | H14 corregido; URLs del objeto de sesión con el host de la sesión; conjunto cerrado de emisores | §2.1, §5.1, §5.2 |
| DS-05 ladrón invisible | R6, y además R2 anula el token no entregado | §5.8 |
| DS-06 generación del access token | `token_gen` / `prev_token_gen`; R3 solo con la generación vigente; gracia definida en R1 | §5.8, §5.10 |
| DS-07 borrado de cuenta contra el CHECK | Revocación en la misma transacción que el `DELETE` | §5.10 |
| DS-08 errores de token | Siempre 400; parámetros duplicados rechazados | §5.5, §5.7, §6.3 |
| DS-09 delegada con `devices` | Delegada = `mail`; tampoco `brand-admin` | §5.11 |
| DS-10 segundo canje | Revoca solo con prueba correcta | §5.6, A-S23 |
| DS-11 oráculo por presupuesto | La casilla inexistente descuenta igual | §5.5 |
| DS-12 aviso borrable | `device.added` a los demás dispositivos | §5.16, §7-6 |
| DS-13 borrar sin re-probar | Solo la web con contraseña de la casilla | §5.15, A-S24 |
| DS-14 lápida corta | No se purga antes de la inactividad si `wipe` no se entregó; regla 9 de la app | §5.14, §5.20 |
| DS-15 CSP y esquema | Gramática exacta; Safari en V-2 | §5.3, §5.5 |
| DS-16 QR | Se queda (decisión de la dirección), al final; dirección mostrada antes de guardar; condiciones para la fase C; cita corregida | §5.17 |
| DS-17 desafío del recurso | Desafío `DPoP` con `algs`; clave equivocada = `invalid_token` | §5.2, §5.7 |
| DS-18 `jti` | Se conserva (ver abajo); largo y hash | §5.7 |
| DS-19 a DS-22 | Citas, orden de despliegue, cookie por transacción, A-M7 reducido | §13, §8, §5.5, §5.12 |
| Huecos 1-11 | Esquema → kind; generaciones; marcadores, no fechas; 120 s desde la creación; `expired` calculado; gramática y duplicados; `Down`; prefijo `ss_`; sesión efímera; puerto ≠ 443; largo del `jti` y un solo header | §5.9, §5.8, §5.13, §5.17, §5.15, §5.3, §8, §5.10, §5.20, §5.1, §5.7 |
| Recortes | Sin modo opcional, sin tabla de clientes, sin PACC ni `-check`, sin preparación de `browser`, conformidad acotada, A-M7 sin refactor | §4, §5.3, §5.18, §1, §11 S8, §5.12 |
| Contrato con M2 | Según lo resuelto: hook tras el commit, vocabulario de M1, lápida que espera al hook, método → alcance, `Accounts()`, vida calculada al enviar, sin vencimiento expuesto, resumen y token de la extensión para después, `device.added` | §7 |
| Pedido aparte | Cierre de streams SSE como rebanada temprana | §11 E1 |

**Donde no seguí a la auditoría, y por qué.**
- **DS-03, el diagnóstico.** La auditoría dice que el ejemplo violaba el perfil. Mi lectura es que el perfil distingue el `resource` del PRM (la URL del endpoint) del parámetro `resource` (la entrada más larga de `protected_resources` que coincida), y que la v1 era coherente con eso. No lo puedo zanjar sin leer el perfil de corrido, y el arreglo propuesto es mejor de todos modos: se adoptó.
- **DS-05, el arreglo.** Contar reintentos solo era insuficiente (punto 3 de §14). Se adoptó y se le sumó la anulación en R2.
- **DS-18, sacar el `jti`.** No estaba entre los recortes aceptados y es lo único que frena una repetición por quien termina el TLS. Se quedó, acotado.
- **DS-16, sacar el QR.** Lo decidió la dirección: se queda.
- **Tope de vida para un stream SSE abierto con un token viejo** (parte de DS-05). En vez de un tope, el stream se cierra cuando su token se anula (R2) y cuando la sesión se revoca. Un tope por tiempo cortaría streams legítimos cada hora.

### De la v2 a la v2.1 (segunda pasada)

| Punto | Resolución | Dónde |
|---|---|---|
| N-1 la memoria de 15 min se podía sondear | Memoria durable de 30 días, renovada en cada intento (tabla `signin_seen`, 0017), y sesión completa en observación 10 min. El residuo quedó reescrito sin atenuar. No se retiene el secreto | §5.19 puntos 4-5 y "Lo que queda" |
| N-2 lista cacheada al ingresar | Lista siempre fresca al ingresar; la caché es solo del refresco; el canje vuelve a comprobar | §5.19-1 |
| N-3 costo de bcrypt | Más de 50 ⇒ `unverifiable`; semáforo de 2; coalescencia; resultado 60 s; límite de ingresos correctos | §5.19-2 |
| N-4 `protected_resources` | Publicada con la única entrada canónica | §5.2, A-S22 |
| N-5 E1 no cumplible | El token corto guarda su sesión ya en E1 | §11 E1 |
| N-10 `NoticeSink` | Después del commit, de mejor esfuerzo; solo el correo es transaccional | §5.16, §7-6, S6 |
| Notas de rebanadas | Marca `MailOnly` en E2; hook nulo marca `hook_done_at`; criterios del modo `limited`; R2 no toca la casilla anterior; revocación mínima en S1 | §5.21, §7-3, §11, §5.8 |
| Presupuesto vaciado por una IP | Parte por IP de 5 sobre 20, solo con proxies de confianza | §5.5 |
| 24 h de una sesión atada con la API caída | Bajado a 6 h, configurable, y declarado | §5.19, §9 |
| Migraciones y paso previo | 0017 = `signin_seen` (E2), 0018 = `sessions` (S1), push desde 0019; P0 con las interfaces de `session` | §7-8, §8, §11 |
