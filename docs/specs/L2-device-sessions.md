# Spec L2 — Sesiones de dispositivo, ingreso de la app nativa y descubrimiento (épica M1)

> **Estado:** BORRADOR v1 para auditoría independiente · **Fecha:** 2026-12-23
> **Autor:** mantenedores de Muu · **Nivel:** L2, revisión reforzada (plan móvil §4)
> **Base:** [plan móvil L3](L3-mobile-app-plan.md) §2, §3 (A-M2, A-M7…A-M10), M1/M2/M5, §7 · [ADR-001](../adr/ADR-001-arquitectura.md) §4-§5 · [ciclo de credenciales](L2-credential-lifecycle.md) §7 (la fase C es esta misma pieza) · [contrato de sesiones delegadas](L2-accounts-api-contract.md) §3 · el código de `internal/jmaphttp`, `internal/store`, `internal/crypto`, `web/src/auth` y `deploy/Caddyfile` al commit `de54ebb`.
> **Solo especificación.** No se codifica hasta que pase la auditoría (plan §9). Las decisiones que necesitan a los mantenedores están en §12; todo lo demás está decidido acá, con su razón y la opción descartada (§4).
> **Hito de cierre:** un teléfono real agrega una cuenta escribiendo dirección y contraseña en la página de ingreso de su Muu, queda adentro con una sesión atada al chip, sobrevive a un `refresh` con la respuesta perdida, y deja de funcionar en el siguiente contacto después de revocarlo desde "Tus dispositivos".

---

## 1. Objetivo y no-alcance

**Objetivo.** Que `muud` sea, en cada host que atiende, un servidor de autorización OAuth para clientes nativos según el perfil `draft-ietf-mailmaint-oauth-public` (§13), y que la sesión resultante sea una fila de una tabla de sesiones única (`kind = delegated | device | browser`), revocable, con alcances explícitos, atada a una clave del hardware del teléfono (DPoP) y a un host. Más: emparejamiento por QR, página "Tus dispositivos", aviso de nuevo dispositivo, señal de borrado remoto y descubrimiento del Muu de un dominio.

**No-alcance.**
- El push (M2, `docs/specs/L2-push.md`). Acá solo se fija lo que M2 necesita de M1 (§7).
- La app (M4-M5). Acá se fijan las obligaciones del cliente que el servidor no puede hacer cumplir (§5.20).
- El cambio del ingreso de la web a sesión de servidor (fase C). Queda **diseñado para ser esta misma pieza** (§5.5, §5.10) y se construye aparte (decisión D-S5).
- Federación con el OAuth2 de Mailcow (fase B), 2FA y passkeys propios: la página de ingreso deja el lugar (§5.5), no los construye.
- App Attest / Play Integrity (plan §5: solo señal futura, nunca requisito).
- Compartir buzones entre cuentas. A-M7 se cumple en el **modelo y el cable**, con un solo elemento (§5.12).

## 2. Lo que el código hace hoy

Verificado leyendo el árbol. Donde un documento dice otra cosa, vale el código y se anota en §2.2.

### 2.1 Hechos

| # | Hecho | Dónde |
|---|---|---|
| H1 | Hay tres formas de autenticar una ruta de casilla: Basic (contraseña validada por IMAP LOGIN real), `Bearer mds1_…` (sesión delegada) y un token corto en la query para SSE y descargas. El esquema del header elige el camino. | `internal/jmaphttp/middleware.go:28-47`, `auth.go:203-267`, `delegated.go:507-554`, `token.go:399-426` |
| H2 | Con Basic, **la contraseña viaja en cada request**. El servidor la valida contra Dovecot y recuerda el resultado positivo 10 min como HMAC bajo una clave aleatoria por proceso; no guarda la contraseña. | `auth.go:215,246,265`, `authcache.go:14-44`, `auth.go:127` |
| H3 | La PWA guarda usuario y contraseña en `sessionStorage` para sobrevivir a una recarga. | `web/src/auth/session.ts:64,74-78` |
| H4 | Todo el I/O de correo (sync, escrituras IMAP, SMTP, Sieve) usa la **app password sellada** de la cuenta (AES-256-GCM, AAD = id de cuenta), nunca la contraseña que tipea el usuario. | `cmd/muud/sync.go:500`, `internal/provision/mint.go:176`, `internal/crypto/crypto.go:380` |
| H5 | El camino Bearer no toca Dovecot ni contraseña alguna: resuelve el hash del token en la tabla, y consulta el estado de la cuenta en el store **en cada request**. | `delegated.go:471-489,534-553`, `auth.go:318-328` |
| H6 | La sesión delegada es opaca (`mds1_` + 32 bytes), se guarda su SHA-256, expira a las 12 h deslizantes con techo de 7 días. Renovar **crea una fila nueva** y acorta la vieja a 60 s. | `delegated.go:99-117,299-314,787-800`, `internal/store/migrations/0013_delegated_sessions.sql:32-55` |
| H7 | La fila de sesión no guarda host, alcances, cliente ni dispositivo. Tiene `issuer NOT NULL` y FK a la cuenta con `ON DELETE CASCADE`. | `0013_delegated_sessions.sql:37-41`, `internal/store/delegated.go:21-33` |
| H8 | "Un dominio, una puerta": el vínculo dominio→host se aplica **después** de probar la credencial, en cada request, y también al acuñar o renovar. Antes de autenticar no revela nada. | `hostbinding.go:53-69`, `middleware.go:42`, `delegated.go:744,776`, `internal/branding/domains.go:12-31` |
| H9 | Suspender o borrar una cuenta, y el diagnóstico `revoked` de su credencial, llaman a un único punto que revoca sesiones delegadas, tokens cortos y la caché de credenciales, juntando los errores. | `cmd/muud/accounts.go:338-368`, `internal/credcheck/diagnose.go:411-415`, `delegated.go:593-600` |
| H10 | Los tokens cortos (push/blob) viven en memoria, se indexan **por cuenta** y se revocan por cuenta, no por sesión. | `token.go:201,301` |
| H11 | Un stream SSE abierto no se cierra por revocación ni por suspensión: no hay código que lo haga. | `eventsource.go` (búsqueda de `revoke`/`suspend` sin resultados; el handler empieza en `:156`) |
| H12 | Límites: bloqueo exponencial por IP+cuenta, **presupuesto global de 20 fallos cada 10 min** hacia Dovecot (para que el fail2ban de Mailcow no banee a Muu), 30 canjes/min por IP y 60 rechazos de bearer/min por IP. La IP real solo se toma de `X-Forwarded-For` si el par TCP es un proxy de confianza. | `auth.go:78-90,127-131`, `lockout.go:8-27`, `delegated.go:122-129`, `clientip.go:92-121` |
| H13 | Una casilla que Muu no atiende recibe el rechazo de contraseña incorrecta **sin LOGIN** (no ser oráculo de contraseñas del Mailcow). | `auth.go:225-239` |
| H14 | La URL base de la sesión JMAP sale del `Host` del request y de `X-Forwarded-Proto`, que se lee **sin comprobar que venga del proxy de confianza**. | `session.go:484-503` |
| H15 | El objeto de sesión JMAP anuncia exactamente una cuenta, la del que ingresó. | `session.go:150-162` |
| H16 | El borde solo manda a `muud` las rutas listadas; el resto es la PWA. El service worker tiene su propia lista de prefijos que no intercepta, y el proxy de desarrollo otra. | `deploy/Caddyfile:136`, `web/public/sw.js:88-112`, `web/vite.config.ts:59` |
| H17 | La CSP del shell fija `form-action 'self'`. El log de acceso tapa los parámetros de query que son capacidades. | `deploy/Caddyfile:199,237-250` |
| H18 | El middleware CORS envuelve **todas** las rutas; con `MUU_JMAP_CORS_ORIGINS=*` responde `Access-Control-Allow-Origin: *`. El preflight concede solo `Authorization, Content-Type`. | `routes.go:241,264`, `cors.go:61-77` |
| H19 | El cliente de la API de Mailcow no lee `attributes.passwd_update`. Nada en Muu se entera de un cambio de contraseña de la casilla. | `internal/mailcow/client.go:193-222` |
| H20 | Existe `Keyring.Derive(label)` para claves que deben sobrevivir a un reinicio; cambia al rotar la clave primaria. | `internal/crypto/crypto.go:164` |
| H21 | Hay una tabla de auditoría append-only de escrituras de la API de cuentas, con columnas genéricas (actor, acción, dirección, resultado, razón). | `0012_service_accounts_and_accounts_api.sql:128-139` |

**Respuesta a la pregunta del plan: ¿una sesión de dispositivo necesita la contraseña del usuario después del ingreso?** No. Por H4 y H5, lo único que hoy vuelve a pedir la contraseña es el camino Basic (H2). Una sesión de dispositivo se construye sobre el camino H5: la contraseña se usa **una vez**, en la página de ingreso, para probar a la persona; después la sesión vive de su propia fila y el correo se mueve con la app password sellada. La consecuencia que hay que aceptar a sabiendas está en §5.19.

### 2.2 Documentos que no coinciden con el código o entre sí

1. **L2-jmap-server §2.2** dice que la caché guarda un hash argon2id; el código usa HMAC-SHA256 con clave por proceso y lo justifica (`authcache.go:20-39`). Vale el código.
2. **Ciclo de credenciales §7** exige que "no aprovisionada" y "contraseña incorrecta" sean indistinguibles **también en tiempo**. Hoy no lo son: H13 contesta sin ir a Dovecot. Se corrige en la página de ingreso (§5.5), no en Basic.
3. **Contrato de cuentas §3.5** dice que el logout revoca "los tokens push/blob que acuñó" esa sesión. El código revoca **todos** los de la cuenta (`delegated.go:818`, por H10). Vale el código; §5.13 lo afina por sesión.
4. **`hostbinding.go:33-35`** afirma que quien no se autenticó "no aprende nada sobre qué dominio vive dónde". El plan pide un endpoint público de confirmación por dominio. Es un cambio de postura deliberado (D-S3).
5. **Migración 0013** dice que "una sesión nunca sobrevive a la casilla que concede" (cascade). El borrado remoto necesita que la **lápida** de la sesión sobreviva al borrado de la cuenta (§5.14). La lápida no concede nada.
6. **Plan M1** pide "access token corto". El perfil que el propio plan adopta (A-M2) exige al menos 10 min y recomienda al menos 1 h. Se arbitra en A-S6.
7. **Plan M1** estima la épica en L (2-4 semanas). Con este alcance son 6-8 semanas (§11).
8. **`session.go:476-477`** dice que derivar la URL de los headers "es seguro porque solo alimenta la respuesta del propio llamador". Deja de ser cierto cuando de esa URL sale un emisor o un `htu`. Regla nueva en §5.2.

## 3. Modelo de amenazas

Activos: el correo de la casilla; la contraseña de la casilla (solo en tránsito por la página de ingreso); la sesión del dispositivo; la clave DPoP (en el chip); la app password sellada (nunca sale de `muud`).

| # | Amenaza | Qué la frena | Qué queda |
|---|---|---|---|
| T1 | **Teléfono robado y desbloqueado** | Revocar desde la web: el siguiente request da `sessionRevoked` (§5.14). La clave no se puede extraer para seguir desde otro equipo. El ladrón **no** puede emparejar otro dispositivo desde el teléfono (§5.17). Cambiar la contraseña en Mailcow cierra las sesiones (§5.13). | Mientras no se revoque, lee y envía. El bloqueo de pantalla es del sistema (plan §5). |
| T2 | **Refresh token robado** (backup, depuración, malware sin acceso a la clave) | Atado a la clave DPoP (RFC 9449 §5): sin la clave no sirve. Además rota, y un token superado revoca la sesión (§5.8). | Presentar un token superado **cierra** la sesión legítima (molestia, no acceso). |
| T3 | **Refresh token y clave robados** (clave en software, equipo rooteado) | Rotación con detección de reuso; aviso de nuevo dispositivo no aplica (es la misma sesión). | Si el atacante refresca al mismo ritmo que el dueño, la detección tarda (hueco conocido del esquema, perfil §9). |
| T4 | **App maliciosa que reclama el redirect** | En iOS el callback llega solo a la app que abrió la sesión; en Android, Auth Tab entrega por callback (§5.4). PKCE S256 y `dpop_jkt` atan el código al que lo pidió: interceptado, no se canjea. | Android con navegador sin Auth Tab: otra app puede **recibir** el código (inútil) y hacer fallar el ingreso. |
| T5 | **App impostora** que inicia su propio ingreso y se hace pasar por Muu | Ninguna prueba criptográfica en v1 (cliente público, RFC 8252 §8.6). La página nombra la app y el dispositivo como **datos no verificados**, nunca aprueba sola, y avisa al buzón. | Una app maliciosa instalada ya puede imitar al navegador entero (perfil §1.2). Solo la attestation lo mejora. |
| T6 | **Página de phishing** (dominio parecido, enlace por mail) | La app nunca muestra un formulario de contraseña propio ni un webview; solo la hoja del sistema, que muestra el dominio. La contraseña sigue siendo phisheable. | Es el límite de la contraseña. Passkeys y fase B lo cierran; la página deja el lugar. |
| T7 | **Dominio malicioso o mal tipeado en el descubrimiento** | El descubrimiento solo confía en lo que TLS autentica bajo el propio dominio; lo que viene de DNS sin autenticar pide confirmación explícita mostrando el host (§5.18). La app muestra host y marca antes de abrir el ingreso. | Un dominio mal tipeado que publique su propio Muu recibe la contraseña (PACC §7.1 lo reconoce). |
| T8 | **Usar la sesión en otro host** de la misma instalación | La fila guarda el host; se compara en cada request; el `htu` de DPoP lo incluye; el vínculo de dominio sigue aplicando (§5.9). | — |
| T9 | **Enumerar casillas** | Fallos idénticos en cuerpo y con piso de tiempo (§5.5). El descubrimiento solo recibe dominios. Lo que depende de la cuenta se dice **después** de una contraseña correcta, como hoy. | El descubrimiento revela que un dominio usa este Muu (D-S3). |
| T10 | **QR robado** (foto, pantalla compartida) | Un solo uso, 120 s, y sobre todo: quien escanea no entra hasta que la web **escribe el número que muestra el teléfono**. Dos reclamos del mismo código lo anulan. | Ingeniería social ("escribí 47"). Aviso al buzón y página de dispositivos. Sin proximidad física (RFC 10027 §6.1.1). |
| T11 | **Proxy del operador comprometido** (termina TLS) | No puede fabricar pruebas DPoP: al perder la posición pierde el acceso. Los `jti` impiden repetir requests. | Ve la contraseña en el ingreso y el correo en tránsito, y puede alterar cuerpos (DPoP no los firma). El proxy es parte de la base de confianza. |
| T12 | **Sesión delegada que se "asciende"** a una de dispositivo de 90 días | Una sesión delegada no puede crear emparejamientos ni usar el endpoint de autorización sin contraseña (§5.17). | — |
| T13 | **Agotar el presupuesto global de fallos** para que nadie pueda ingresar | La página de ingreso gasta del mismo presupuesto (tiene que hacerlo, H12). Los teléfonos ya ingresados no dependen de Dovecot para refrescar. | Igual que hoy: un atacante puede demorar ingresos nuevos. Menos impacto que hoy. |
| T14 | **Registro de clientes abusado** (llenar la tabla, nombres engañosos) | Id determinístico (el mismo registro no crece), tope y límite por IP, metadata tratada como hostil (§5.3). | Nombres engañosos visibles como "no verificado". |
| T15 | **Aviso de nuevo dispositivo imitado** por phishing | El aviso real no pide contraseña ni lleva a un formulario: lleva a "Tus dispositivos". | La imitación sigue siendo posible; es correo. |

## 4. Arbitrajes

| # | Decisión | Por qué | Descartado |
|---|---|---|---|
| A-S1 | **Perfil `draft-ietf-mailmaint-oauth-public-08` como contrato**, fijado a esa versión; lo que el perfil deja libre se decide acá. | Es el único perfil escrito para "una app, muchos servidores que no la conocen". Es borrador de WG (§13): se pinnea la versión y se revisa en cada release. | OAuth genérico a medida: reinventa el registro abierto y el descubrimiento. |
| A-S2 | **Redirect por esquema privado en dominio inverso**, entregado por `ASWebAuthenticationSession` (iOS) y Auth Tab (Android). **No** https reclamado. | Ver §5.4: una app, un binario; los dominios asociados van dentro del binario. El perfil lo prohíbe expresamente (§4.2). | https reclamado en el host del operador (imposible); https reclamado en un dominio del publicador (mete al publicador en el medio de cada ingreso, contra P4). |
| A-S3 | **DPoP obligatorio por defecto** (`MUU_OAUTH_DPOP=required`); el operador puede pasarlo a `optional`. | Regla 2. Aflojar después es fácil; endurecer después rompe usuarios. No hay hoy ningún cliente de terceros del perfil que verificar. En `optional` el servidor cumple el perfil al pie de la letra. | `optional` por defecto: deja la opción más débil como destino. |
| A-S4 | **Solo ES256** para DPoP. | Las claves del Secure Enclave y de StrongBox son P-256 (§13). stdlib de Go, sin dependencias. | EdDSA además: más superficie sin hardware que lo use. Se agrega cuando haga falta. |
| A-S5 | **Nonce de servidor obligatorio** en el endpoint de tokens y en los recursos, con clave aleatoria **por proceso**; `jti` en memoria. | El nonce acota la vida de una prueba sin depender del reloj del teléfono (RFC 9449 §8). Clave por proceso: un reinicio invalida toda prueba previa, así la pérdida del almacén de `jti` no abre un hueco. Precedente: `token.go`, `authcache.go`. | Clave derivada persistente + tabla de `jti`: estado durable para ahorrar un viaje por reinicio. |
| A-S6 | **Access token de 1 h**, opaco, verificado contra la tabla en cada request. | El perfil recomienda ≥1 h. La revocación es inmediata igual (H5) y el robo aislado no sirve (DPoP): acortarlo solo multiplica refrescos en redes malas. | 5-10 min ("corto" del plan): incumple la recomendación sin ganar nada con token opaco. JWT autocontenido: pierde la revocación inmediata. |
| A-S7 | **Refresh token derivado, no guardado**: `HMAC(clave de la sesión, generación)`; la clave de sesión va sellada con el keyring. | Hace exacto el caso de la respuesta perdida (devolver **el mismo** token nuevo) y permite autenticar cualquier generación vieja para detectar reuso, sin guardar historial. Una copia de la base sin la master key no fabrica tokens. | Guardar hashes de todas las generaciones; guardar el token nuevo en claro "un rato". |
| A-S8 | **Rotar siempre**, aunque el perfil permita no rotar cuando hay DPoP. | Defensa en profundidad cuando la clave es de software, y es lo que da evidencia de robo. | No rotar con DPoP: más simple, sin detección. |
| A-S9 | **Página de ingreso renderizada por `muud`, sin JavaScript**, fuera del bundle de la PWA. | La superficie donde se tipea la contraseña tiene que ser mínima y no depender del service worker ni de un bundle de un mega. La marca ya vive en el servidor. | Ruta de la PWA: carga el bundle entero en la hoja del sistema y hereda su CSP (`style-src 'unsafe-inline'`). |
| A-S10 | **Una tabla `sessions`**, renombrando `delegated_sessions` en el lugar. | Las sesiones vivas del portal sobreviven a la migración; un solo camino de búsqueda por hash. | Tabla nueva al lado: dos caminos de revocación, y la mutación que mata uno deja verde al otro (lección de 2026-09-16). |
| A-S11 | **La sesión se ata al host** además del dominio. | Emisor, `htu` y marca son por host. Hoy una sesión vale en cualquier host genérico (H7). | Solo el vínculo de dominio. |
| A-S12 | **Alcance requerido por ruta en la tabla de rutas**, y mapa capability→alcance para JMAP; lo no mapeado se niega. | A-M10 por construcción, con el mismo patrón que `public`/`tokenScope`/`serviceScope` (`routes.go:53,61,76`) y un pin por test. | Chequeos dentro de cada handler. |
| A-S13 | **Lápidas**: la fila revocada de un dispositivo dura 30 días y sobrevive al borrado de la cuenta. | Sin lápida, un teléfono de una cuenta borrada recibe "token inválido" y nunca la señal de borrado. | Cascade puro (H7). |
| A-S14 | **Cambio de contraseña en Mailcow cierra las sesiones**, detectado al refrescar leyendo `passwd_update` por la API; si la API no contesta, no se cierra nada. | Es lo que la gente espera, y es el remedio de T1. Fallar abierto ante la API caída sigue A-3 del ciclo de credenciales (un mantenimiento no puede desloguear a todos). | Sondear todas las casillas cada N minutos; no detectar. |
| A-S15 | **Se aceptan app passwords en el ingreso** (lo que Dovecot acepte), y se documenta la consecuencia. | Las casillas con 2FA o con proveedor de identidad **no tienen otro camino** hasta la fase B. No hay forma barata de distinguirlas. | Rechazarlas: deja afuera a esas casillas. |
| A-S16 | **Emparejar por QR solo desde una sesión web que probó la contraseña**; nunca desde una delegada ni desde un teléfono. Confirmación escribiendo un número de dos dígitos. | T10 y T12. Tipear obliga a mirar el teléfono propio. | Elegir entre tres números (1/3 a ciegas); aprobar con un clic. |
| A-S17 | **Aviso de nuevo dispositivo por IMAP APPEND** a Recibidos. | Funciona también en casillas de solo lectura (sin SMTP), no depende de DKIM ni de límites de envío, y dispara el aviso en los otros dispositivos. | SMTP a sí mismo. |
| A-S18 | **Descubrimiento con tres respuestas** (`here`/`elsewhere`/`unknown`) y **solo por dominio**. | Evita que la persona escriba la contraseña en la puerta equivocada, sin tocar casillas. | Devolver la lista de dominios; aceptar direcciones. |
| A-S19 | **Sin CORS en `/oauth/*`**, aunque la instalación lo abra para JMAP. | H18. El perfil excluye clientes web; nada legítimo llama a estos endpoints desde otro origen. | Heredar la política de JMAP. |
| A-S20 | **Tope de 20 dispositivos por cuenta**; al llegar se niega el ingreso con un código propio. | Desalojar al más viejo le daría a un atacante con la contraseña la forma de echar al dueño. | LRU. |

## 5. Diseño

### 5.1 Topología y rutas

```
internal/oauth/        — metadata, registro de clientes, transacción de autorización, PKCE,
                         DPoP (parseo, verificación, nonce, jti), máquina de estados del refresh
internal/session/      — el modelo de sesión (kinds, alcances, razones), el hook de revocación,
                         el barrido de lápidas y expiraciones
internal/store/        — sessions.go (reemplaza a delegated.go), oauth.go; migración 0017
internal/jmaphttp/     — rutas /oauth/* y /.well-known/oauth-*, esquema DPoP en requireAuth,
                         alcance por ruta; delegated.go queda como un kind sobre la misma tabla
cmd/muud              — cableado; cmd/muuctl: `session …`, `discovery print-dns`, `oauth clients`
web/                   — pantalla "Tus dispositivos", "Agregar a tu teléfono" (QR)
```

Rutas nuevas, todas de `muud`, todas por host:

| Ruta | Método | Autenticación | Para qué |
|---|---|---|---|
| `/.well-known/oauth-authorization-server` | GET | pública | Metadata (RFC 8414) |
| `/.well-known/oauth-protected-resource/.well-known/jmap` | GET | pública | Metadata del recurso (RFC 9728 §3.1) |
| `/oauth/register` | POST | pública | Registro de cliente (RFC 7591), sin token inicial |
| `/oauth/authorize` | GET, POST | pública (se autentica sola) | Página de ingreso |
| `/oauth/token` | POST | se autentica sola | Canje, refresco, emparejamiento |
| `/oauth/revoke` | POST | se autentica sola | RFC 7009: la app cierra su sesión |
| `/oauth/sessions`, `/oauth/sessions/{id}/revoke`, `/oauth/sessions/revoke-others` | GET, POST | casilla, alcance `devices` | "Tus dispositivos" |
| `/oauth/pairing`, `/oauth/pairing/{id}`, `/oauth/pairing/{id}/approve` | POST, GET, POST | casilla con contraseña probada | QR, lado web |
| `/oauth/pairing/claim` | POST | prueba DPoP | QR, lado teléfono |
| `/oauth/discovery` | GET | pública | Confirmación por dominio |
| `/.well-known/user-agent-configuration.json` | GET | pública, solo en `ua-auto-config.<dominio>` | PACC (experimental) |

Las públicas entran al **pin del conjunto público** (`branding_test.go`) nombradas una por una. Con `MUU_OAUTH=0` todas contestan el 404 genérico byte a byte (`routes.go:233`).

**Tres listas que deben moverse juntas** (H16): el matcher de `deploy/Caddyfile:136` gana `/oauth/*` y `/.well-known/oauth-*`; `web/public/sw.js:88-112` gana los mismos prefijos (si no, el service worker de una PWA instalada contesta la navegación a `/oauth/authorize` con `index.html`, porque Custom Tabs comparte el almacenamiento del navegador); `web/vite.config.ts` ídem. Un test compara las tres contra la tabla de rutas de `muud`.

**Log del borde** (H17): se agregan al filtro `login_hint` (es una dirección de casilla) y el borrado de `resp_headers>Location` y `request>headers>DPoP` en `/oauth/*` (el código de autorización viaja en `Location`). `caddy_log_test.go` lo exige. *No verificado: qué headers tapa Caddy por defecto en esta versión; por eso se filtra explícitamente.*

### 5.2 Emisor, host y metadata

- **Emisor** = `https://` + `branding.NormalizeHost(r.Host)`, sin puerto ni path. Cada puerta es su propio emisor; un token emitido en una no vale en otra (T8). v1 exige el puerto 443.
- **El esquema nunca sale de `X-Forwarded-Proto`** (H14): para emisor y `htu` es siempre `https`. `MUU_OAUTH_ALLOW_HTTP=1` existe solo para desarrollo y lo grita en el log.
- La metadata lleva `Cache-Control: no-store` y `Vary: Host`.

```http
GET /.well-known/oauth-authorization-server HTTP/1.1
Host: mail.example.com
```
```json
{
  "issuer": "https://mail.example.com",
  "authorization_endpoint": "https://mail.example.com/oauth/authorize",
  "token_endpoint": "https://mail.example.com/oauth/token",
  "registration_endpoint": "https://mail.example.com/oauth/register",
  "revocation_endpoint": "https://mail.example.com/oauth/revoke",
  "revocation_endpoint_auth_methods_supported": ["none"],
  "response_types_supported": ["code"],
  "grant_types_supported": ["authorization_code", "refresh_token",
    "https://github.com/GrupoNU/muu/ns/grant/pairing"],
  "token_endpoint_auth_methods_supported": ["none"],
  "code_challenge_methods_supported": ["S256"],
  "authorization_response_iss_parameter_supported": true,
  "dpop_signing_alg_values_supported": ["ES256"],
  "scopes_supported": ["urn:ietf:params:oauth:scope:mail",
    "https://github.com/GrupoNU/muu/ns/scope/devices",
    "https://github.com/GrupoNU/muu/ns/scope/push"],
  "protected_resources": ["https://mail.example.com"],
  "muu_dpop_required": true,
  "muu_pairing_endpoint": "https://mail.example.com/oauth/pairing/claim",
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

El 401 sin credencial del recurso de sesión agrega, **además** del desafío Basic de hoy (`auth.go:379-383`), un segundo header `WWW-Authenticate: Bearer resource_metadata="https://mail.example.com/.well-known/oauth-protected-resource/.well-known/jmap"` (RFC 9728 §5.1). Un test con el cliente de terceros de referencia confirma que dos desafíos no lo rompen.

### 5.3 Registro de clientes (también para builds comunitarios)

Registro dinámico abierto, RFC 7591, como exige el perfil §4.1: **no hay lista de apps permitidas**. La app oficial se registra igual que un build comunitario; nadie necesita pedirle nada al operador ni al publicador.

- Obligatorios: `redirect_uris`, `token_endpoint_auth_method: "none"`, `grant_types`, `response_types`, `scope`, `client_name`. Opcionales: `software_id`, `software_version`, `client_uri`, `logo_uri`, `tos_uri`, `policy_uri`, `dpop_bound_access_tokens`.
- **Redirects aceptados** (perfil §4.2): esquema privado con al menos un punto, sin `..` ni fragmento; o `http://127.0.0.1/…` y `http://[::1]/…` (cualquier puerto al autorizar). Cualquier otro, `https` incluido: `invalid_redirect_uri`.
- **Id determinístico:** `client_id = "mc1_" + base64url(SHA-256(JSON canónico de la metadata aceptada, sin software_version))`. Registrar dos veces lo mismo devuelve el mismo id y no agrega fila (perfil §4.3 lo permite). Nunca se emite secreto.
- **La metadata es hostil:** se escapa al mostrarla, se le quitan caracteres de control y de dirección de texto, `client_name` se corta a 64; **nunca se descarga** `logo_uri` ni ninguna URL del registro (perfil §9). La pantalla dice "La app dice llamarse…", nunca "verificada".
- Alcances desconocidos se descartan en el registro; la respuesta devuelve los aceptados.
- Vida del registro: válido mientras alguna sesión lo use y al menos 24 h desde el último registro; después se purga. `invalid_client` ⇒ la app se registra de nuevo (perfil §4.5).
- Límites: 10 registros por hora por IP; tope `MUU_OAUTH_CLIENTS_MAX` (10.000); al tope se purgan los no usados más viejos y, si no alcanza, 429.
- Con `MUU_OAUTH_DPOP=required`, un registro sin `dpop_bound_access_tokens: true` se acepta pero su autorización falla con `invalid_request` / `dpop_required`, para que el mensaje sea claro en vez de un registro rechazado sin explicación.

```http
POST /oauth/register HTTP/1.1
Host: mail.example.com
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

{"client_id":"mc1_Zq3…","client_id_issued_at":1798000000,"client_name":"Muu",
 "redirect_uris":["com.example.muu:/oauth/callback"],"token_endpoint_auth_method":"none",
 "grant_types":["authorization_code","refresh_token"],"response_types":["code"],
 "scope":"urn:ietf:params:oauth:scope:mail https://github.com/GrupoNU/muu/ns/scope/devices https://github.com/GrupoNU/muu/ns/scope/push",
 "dpop_bound_access_tokens":true}
```

`com.example.muu` es un marcador: el identificador real depende de D-S1.

### 5.4 El redirect, resuelto

El problema: la app es **un binario**, y cada operador tiene **un host distinto** que el binario no conoce.

- **https reclamado en el host del operador: imposible.** En iOS los dominios asociados son una lista dentro del entitlement de la app, y cada dominio debe servir un archivo que nombra a la app (§13). En Android los hosts de App Links se declaran en el manifest; el comodín es solo de subdominios de un dominio fijo (§13). Una app publicada no puede reclamar `mail.example.com` de un operador que no conoce.
- **https reclamado en un dominio del publicador: descartado.** Funcionaría (un solo dominio en el binario), pero cada ingreso de cada instalación pasaría por un servidor del publicador, que vería el código y el host del operador. PKCE lo hace inútil para canjear, pero mete un tercero y un punto único de falla en el ingreso, contra P4. Además el servidor de autorización no puede saber si un `https` lo reclamó una app o es una página web: por eso el perfil lo prohíbe (§4.2), y de paso deja fuera a los clientes web, que son el vector de phishing por flujo legítimo.
- **Esquema privado en dominio inverso: elegido** (RFC 8252 §7.1; lo único que el perfil permite junto con loopback). Sirve contra cualquier host. Su debilidad clásica (otra app registra el mismo esquema) se cierra por plataforma:
  - **iOS:** `ASWebAuthenticationSession` garantiza que solo la sesión de la app que la abrió recibe el callback, aunque otra app registre el esquema (§13).
  - **Android:** Auth Tab (Chrome 137+) entrega el resultado por callback directo, sin intent. Si el navegador por defecto no lo soporta, cae a Custom Tabs con intent (§13): ahí otra app puede recibir el código.
  - **En todos los casos** el código solo se canjea con el `code_verifier` (PKCE S256) y con una prueba de la clave cuyo thumbprint viajó como `dpop_jkt` (RFC 9449 §10). Interceptado, no sirve; a lo sumo hace fallar ese intento.
- **Lo que ningún redirect resuelve:** que una app distinta inicie su propio ingreso (T5). No hay identidad de cliente demostrable sin attestation.

`redirect_uri` se compara por igualdad exacta con el registrado (RFC 9700 §2.1), salvo el puerto en loopback. Si el `client_id` o el redirect no son válidos se muestra una página de error y **no** se redirige (RFC 9700 §4.11.2).

### 5.5 La página de ingreso

`GET /oauth/authorize` la sirve `muud`. Es HTML con un formulario, **sin JavaScript**, con la marca del host (nombre, logo, color primario ya derivado a AA, pie legal) tomada del branding store del servidor.

**Parámetros** (perfil §5.1): `client_id`, `redirect_uri`, `response_type=code`, `scope`, `code_challenge`, `code_challenge_method=S256`, `resource` (debe ser el propio origen o una URL bajo él; si no, `invalid_target`), `state`, `login_hint` (opcional), `dpop_jkt` (obligatorio si DPoP es obligatorio). Propios y opcionales, solo para mostrar: `device_name` (≤64, saneado) y `device_platform` (`ios` | `android` | otro ⇒ `unknown`). `prompt` y lo desconocido se ignoran.

**Qué muestra.** Marca del host. "**{client_name}** quiere acceder a tu correo desde **{device_name}**" con la nota "Estos nombres los informa la app; Muu no puede verificarlos". Campo de dirección (precargado con `login_hint`), campo de contraseña, botón. **Nada de la página depende de si la dirección existe**: no hay avatar ni nombre antes de probar la contraseña.

**Cabeceras.**
```
Content-Security-Policy: default-src 'none'; style-src 'self'; img-src 'self'; font-src 'self';
                         form-action 'self' com.example.muu:; frame-ancestors 'none'; base-uri 'none'
Cache-Control: no-store
Referrer-Policy: no-referrer
X-Frame-Options: DENY
Cross-Origin-Opener-Policy: same-origin
```
`form-action` lleva el **esquema del redirect ya validado** de esa transacción (o `http://127.0.0.1:* http://[::1]:*` en loopback): los navegadores basados en Chromium aplican `form-action` también a los redirects que siguen al envío de un formulario, y con solo `'self'` bloquearían la vuelta a la app. *No verificado en dispositivo: spike V-2.* El estilo sale de una hoja propia servida por `muud` (sin `'unsafe-inline'`); el color de marca se aplica con una hoja por host, no con `style=""`.

**CSRF y transacción.** El GET valida todo y devuelve: (a) un campo oculto `txn` = los parámetros validados más un vencimiento de 10 min y un identificador aleatorio, sellados con AEAD bajo una clave derivada (`Derive("oauth-authz-txn-v1")`); (b) una cookie `__Host-muu_authz` (HttpOnly, Secure, SameSite=Strict, Path=/, 10 min) cuyo hash va dentro de `txn`. El POST exige cookie y `txn` coincidentes y vigentes, `Origin` igual al emisor y, si viene, `Sec-Fetch-Site: same-origin`. No se crea fila hasta emitir el código. **No hay cookie de sesión del servidor de autorización**: cada autorización pide la contraseña (RFC 8252 §8.6), así que no hay nada que un segundo cliente pueda aprovechar.

**Validación de la contraseña.** Por el mismo mecanismo que Basic (H12, H13), expuesto como una función que no escribe HTTP: bloqueo por IP+cuenta, presupuesto global, consulta al store antes que a Dovecot, coalescencia. No usa ni llena la caché de credenciales.

**Fallos indistinguibles (corrige §2.2-2).** "Dirección o contraseña incorrectas" es una sola respuesta para: contraseña incorrecta, casilla no aprovisionada, dirección mal formada. Todo fallo se entrega **no antes** de `MUU_OAUTH_FAILURE_FLOOR` (3 s por defecto, por encima de la demora de fallo de autenticación de Dovecot) contado desde el inicio del request; una métrica cuenta las veces que el fallo real tardó más que el piso, que es cuando la diferencia volvería a verse.

**Después de una contraseña correcta** (y solo entonces, como hoy):

| Situación | Qué ve la persona | Código de la página |
|---|---|---|
| Cuenta normal | Vuelve a la app | — |
| **Solo lectura** | Entra. El servidor sigue negando el envío; la sesión JMAP lo anuncia como hoy (`session.go:107,157`) | — |
| Suspendida / deshabilitada / en borrado | "Tu casilla está suspendida. Hablá con tu administrador." | `suspended` / `disabled` / `deleting` |
| Credencial de Muu revocada en Mailcow | "Muu perdió el acceso a tu casilla. Tu administrador tiene que repararlo." | `credential_revoked` |
| Dominio de otra puerta | "Esta casilla ingresa por **mail.example.org**" con el enlace | `wrong_host` |
| 20 dispositivos | "Llegaste al máximo de dispositivos. Cerrá alguno desde la web." | `too_many_devices` |

En esos casos no se emite código: la app recibe `error=access_denied` con `iss` y `state`, y la página ya explicó el motivo. (El motivo no viaja en el redirect: iría a cualquier app que reclame el esquema.)

**Usuarios de app password.** La página acepta lo que Dovecot acepte (A-S15) y lo dice: "Contraseña de tu casilla. Si tu casilla usa verificación en dos pasos, usá una contraseña de aplicación." Consecuencia en §5.19.

**Lugar para 2FA y proveedor de identidad.** La validación es un paso detrás de una interfaz (`Authenticator` de la página: recibe el formulario, devuelve identidad o un paso siguiente). Hoy hay un paso (contraseña). La fase B agrega "Continuar con Mailcow" como otro paso que redirige al proveedor y vuelve a la misma transacción; passkeys agregan un script chico y `script-src` con hash. **La app no cambia en ninguno de los dos casos**, que es todo el sentido de A-M2. La sesión guarda `authn` (`password` | `pairing` | `delegated`; futuros: `idp`, `passkey`).

**La misma página para la web (fase C).** Para `kind = browser` la página, tras validar, crea la sesión y fija la cookie `__Host-muu_session` directamente; no hay código ni tokens en JavaScript. M1 deja listo: la tabla, la página, la validación compartida y la regla de precedencia (§5.9). Las reglas de cookie del ciclo de credenciales §7 se adoptan tal cual.

### 5.6 El código de autorización

256 bits aleatorios, se guarda su SHA-256. Vence a los **10 minutos exactos** (el perfil §5.5 pide que no venza antes; RFC 6749 recomienda no más). Un uso. Atado a: cliente, redirect, `code_challenge`, `dpop_jkt`, cuenta, host, alcances concedidos, nombre de dispositivo. Un segundo canje del mismo código **revoca la sesión** que produjo el primero.

Respuesta: `303` a `redirect_uri?code=…&state=…&iss=https%3A%2F%2Fmail.example.com` (RFC 9207 §2: `iss` también en los errores).

### 5.7 Endpoint de tokens y DPoP

`POST /oauth/token`, `application/x-www-form-urlencoded`, sin autenticación de cliente. Límite: 60/min por IP y 30/min por sesión.

**Canje:** `grant_type=authorization_code`, `code`, `code_verifier`, `client_id`, `redirect_uri`, `resource`. Se vuelve a comprobar el estado de la cuenta y el vínculo de host (pudo cambiar en esos minutos). La sesión, el aviso de nuevo dispositivo pendiente y la fila de auditoría se crean en **una transacción**.

**Prueba DPoP** (RFC 9449 §4.3), en este orden; cualquier fallo es `invalid_dpop_proof` salvo donde se indica:
1. Un solo header `DPoP`; JWT de tres partes ≤ 4 KiB; `typ = dpop+jwt`; `alg = ES256`; `jwk` con `kty=EC`, `crv=P-256`, punto sobre la curva, **sin** parte privada.
2. Firma válida (formato JWS: `R‖S` de 64 bytes, no ASN.1).
3. `htm` = método; `htu` = `https://<host normalizado><path>` comparado tras normalización de sintaxis (minúsculas en esquema y host, sin puerto por defecto), ignorando query y fragmento. El path es el que recibe `muud`: el borde no lo reescribe, y un test del Caddyfile lo pinnea.
4. `nonce` presente y vigente; si falta o venció: `400 use_dpop_nonce` con `DPoP-Nonce` (RFC 9449 §8). En los recursos: `401` con `WWW-Authenticate: DPoP error="use_dpop_nonce"` (§9).
5. `iat` a no más de 15 min del reloj del servidor (`muu_code: clock_skew` si no, para que la app pueda decir "revisá la hora del teléfono"). El nonce es lo que de verdad acota la vida de la prueba.
6. `jti` no visto para ese thumbprint dentro de la ventana del nonce.
7. Thumbprint (RFC 7638) igual al `dpop_jkt` del código (canje) o al de la sesión (refresco, recursos): si no, `muu_code: dpop_key_mismatch`.
8. En recursos: `ath` = SHA-256 del access token (RFC 9449 §7).

**Nonce.** `base64url(época ‖ HMAC(clave, época))`, época = 5 min; se aceptan la actual y la anterior (5-10 min de vida). Clave aleatoria **por proceso**, una para el endpoint de tokens y otra para los recursos (RFC 9449 §9: son distintos). Toda respuesta trae `DPoP-Nonce` vigente, así el cliente casi nunca paga el viaje extra; lo paga al despertar tras más de 10 min y tras un reinicio de `muud`.

**`jti`.** En memoria, un conjunto por sesión (por thumbprint antes de que exista sesión), con ventana igual a la del nonce y tope de 4096 entradas; al tope, `429` con `Retry-After` (un cliente de correo que hace 7 requests por segundo sostenidos durante 10 minutos está mal). Un reinicio borra el conjunto **y** cambia la clave del nonce: toda prueba anterior deja de valer, no hay ventana de repetición.

**Restricción declarada:** esto supone **un solo proceso `muud`**, como hoy. Con más de una réplica, la clave del nonce y el conjunto de `jti` deben compartirse; es un requisito previo de cualquier trabajo de réplicas.

**Respuesta** (perfil §6.2: `expires_in` y `scope` siempre):
```http
POST /oauth/token HTTP/1.1
Host: mail.example.com
Content-Type: application/x-www-form-urlencoded
DPoP: eyJ0eXAiOiJkcG9wK2p3dCIsImFsZyI6IkVTMjU2IiwiandrIjp7…

grant_type=authorization_code&code=Qm9…&code_verifier=dBjf…&client_id=mc1_Zq3…
&redirect_uri=com.example.muu%3A%2Foauth%2Fcallback&resource=https%3A%2F%2Fmail.example.com
```
```http
HTTP/1.1 200 OK
Cache-Control: no-store
DPoP-Nonce: AAAB9c…

{"token_type":"DPoP","access_token":"mat1_9vXk…","expires_in":3600,
 "refresh_token":"mrt1_AAEC…","scope":"urn:ietf:params:oauth:scope:mail https://github.com/GrupoNU/muu/ns/scope/devices https://github.com/GrupoNU/muu/ns/scope/push",
 "muu_device_id":"dv_k3J9s0QxT1u2V3w4X5y6Zg","muu_login":"ana@example.com",
 "muu_jmap_session":"https://mail.example.com/.well-known/jmap"}
```
No hay `accountId` en la respuesta, a propósito (A-M7): las cuentas se leen del objeto de sesión JMAP.

### 5.8 Rotación del refresh token, con la carrera decidida

**Forma del token.** `mrt1_` + base64url( `sid` (16 bytes, público) ‖ `gen` (uint32) ‖ `mac` (32 bytes) ), con `mac = HMAC-SHA256(k_s, "rt" ‖ sid ‖ gen)`. `k_s` son 32 bytes aleatorios por sesión, sellados en la fila con el keyring y AAD = id de sesión (A-S7). El servidor no guarda ningún refresh token ni su hash: guarda `rt_gen` (la generación vigente) y `rt_confirmed`.

**Vida.** No vence mientras se use; vence a los 90 días sin usar (`MUU_DEVICE_SESSION_IDLE`; el perfil §6.5 no admite menos de 30). Sin techo absoluto por defecto (`MUU_DEVICE_SESSION_MAX=0`).

**Reglas.** Todo refresco corre dentro de una transacción con `SELECT … FOR UPDATE` sobre la fila (perfil §6.4: atómico por autorización). Sea `g` = `rt_gen` y `t` la generación del token presentado.

| Regla | Condición | Qué hace el servidor |
|---|---|---|
| **R0** | `mac` inválido, `sid` desconocido, o `t > g` | `invalid_grant` / `token_invalid`. **No revoca nada**: quien solo conoce un `sid` no puede cerrar una sesión. |
| **R1** — vigente | `t = g` | Marca confirmada la generación `g` (presentar el token prueba que llegó), pasa a `g+1`, `rt_confirmed = false`, emite access token nuevo. Devuelve `RT(g+1)`. |
| **R2** — respuesta perdida | `t = g−1` y `rt_confirmed = false` | **No** avanza la generación. Devuelve **el mismo** `RT(g)` (recalculado) y un access token **nuevo**; el anterior sigue valiendo 60 s. Se puede repetir sin límite. |
| **R3** — confirmación | El access token de la generación `g` se usa con éxito en un recurso, **o** `RT(g)` llega al endpoint de tokens | `rt_confirmed = true`. Desde ahí `RT(g−1)` está superado. Un request que falla la autenticación no confirma nada. |
| **R4** — reuso | `mac` válido y (`t < g−1`, o `t = g−1` con `rt_confirmed = true`) | Revoca la sesión (`refresh_reuse`), audita, cuenta la métrica. `invalid_grant` / `refresh_reuse`. Se evalúa **antes** que la prueba DPoP y que cualquier otro parámetro (perfil §6.4), y también si el token superado llega a `/oauth/revoke`. |
| **R5** | Sesión revocada o vencida | `invalid_grant` / `session_revoked` o `session_expired`, con la señal de §5.14. |

Orden de evaluación: R0, R5, R4, y recién entonces DPoP, cliente y estado de la cuenta; al final R1 o R2. La respuesta se escribe **después** del commit; si el commit falla, `503` y el cliente reintenta con el mismo token (cae en R1).

**Por qué R2 devuelve el mismo token** (perfil §6.4): si quien presentó `RT(g−1)` era un ladrón y no el dueño, los dos terminan con el mismo `RT(g)`; el primero que lo use confirma y avanza, y el otro cae en R4.

**Casos de red mala, uno por uno.**
- La respuesta se pierde, el cliente reintenta: R2, las veces que haga falta, durante días si estuvo sin red.
- `muud` cae entre el commit y la respuesta: ídem, R2.
- El cliente recibe la respuesta pero muere antes de guardar el token nuevo: sigue teniendo `RT(g−1)` y nunca usó el access token nuevo ⇒ R2.
- El cliente usa el access token nuevo **antes** de guardar el refresh nuevo, y muere: confirmó (R3) y solo tiene `RT(g−1)` ⇒ R4, vuelve a ingresar. Es el costo de violar la regla del cliente; por eso la regla está en §5.20.
- Dos refrescos simultáneos con `RT(g)`: el primero hace R1; el segundo llega con un token que ahora es `g−1` sin confirmar ⇒ R2. Los dos access tokens valen (60 s de gracia para el primero).
- Restauración de un backup del teléfono con un token viejo y la misma clave del chip: R4. Molesto y correcto: el servidor no distingue eso de un robo.

**Access token.** `mat1_` + 32 bytes aleatorios; se guarda el SHA-256 en `token_hash`; el anterior en `prev_token_hash` con su vencimiento de gracia.

### 5.9 Uso en los recursos

```http
POST /jmap/api HTTP/1.1
Host: mail.example.com
Authorization: DPoP mat1_9vXk…
DPoP: eyJ0eXAiOiJkcG9wK2p3dCIsI…
```

`requireAuth` (`middleware.go:28`) gana un tercer esquema. En orden: hash del token → fila; revocada o vencida ⇒ §5.14; **host de la fila = host del request** (A-S11; las filas delegadas viejas sin host se rigen solo por el vínculo de dominio, y a los 7 días no queda ninguna); prueba DPoP; estado de la cuenta en el store (`refuseAccountLifecycle`, sin cambios); vínculo de dominio (`admitHost`, sin cambios); alcance de la ruta (§5.11); R3; `last_seen_at` con el límite de una escritura por minuto que ya existe (`delegated.go:120`).

- Un token atado a DPoP presentado como `Bearer` se rechaza (RFC 9449 §7.2). `Authorization: DPoP` sin header `DPoP`, también.
- **Precedencia** (ciclo de credenciales §7): un header `Authorization` gana sobre una cookie; un request con **dos identidades** se rechaza con 400.
- Igual que hoy, la sesión válida se sirve aunque el presupuesto de rechazos de su IP esté agotado (`delegated.go:500-506`).
- Una sesión de dispositivo no necesita tokens en la query: la app pone headers en SSE y descargas. Si igual acuña tokens cortos (`/jmap/token`), quedan **atados a la sesión** (`tokenGrant` gana el id de sesión; hoy es por cuenta, H10) y mueren con ella.
- **Streams SSE** (H11): la suscripción registra el id de sesión; revocar la sesión, suspender o borrar la cuenta **cierra el stream**. Un stream no se corta porque venza el access token con el que se abrió: vive mientras viva la sesión.

Costo por request: una lectura indexada (ya existe) más una verificación ECDSA P-256. No afecta la vara de <100 ms.

### 5.10 La tabla de sesiones

Migración 0017: `ALTER TABLE delegated_sessions RENAME TO sessions` y columnas nuevas. Las columnas existentes conservan nombre y significado.

| Columna | Tipo | delegated | device | browser (fase C) |
|---|---|---|---|---|
| `id` | bigint PK | interno | interno | interno |
| `public_id` | text UNIQUE NOT NULL | relleno al migrar | **el id de dispositivo** (§7) | id de sesión |
| `kind` | text CHECK | `delegated` | `device` | `browser` |
| `account_id` | bigint FK, **`ON DELETE SET NULL`** | cuenta | **principal del ingreso** (§5.12) | principal |
| `host` | text NULL | host del canje (NULL en filas viejas) | emisor | host |
| `issuer` | text NULL (era NOT NULL) | `iss` del portal | NULL | NULL |
| `client_id` | text NULL → `oauth_clients` | NULL | cliente | NULL |
| `token_hash` | bytea UNIQUE | hash de `mds1_` | hash del access token vigente | hash de la cookie |
| `prev_token_hash`, `prev_token_expires_at` | bytea, timestamptz | — | access token anterior y su gracia | — |
| `expires_at` | timestamptz | deslizante 12 h | vencimiento del access token | deslizante |
| `absolute_expires_at` | timestamptz **NULL** | techo 7 d | NULL salvo `MUU_DEVICE_SESSION_MAX` | techo |
| `idle_expires_at` | timestamptz NULL | — | último refresco + 90 d | según "mantener sesión" |
| `rt_key_sealed`, `rt_gen`, `rt_confirmed` | bytea, int, bool | — | §5.8 | — |
| `dpop_jkt` | text NULL | — | thumbprint | — |
| `scopes` | text[] NOT NULL | conjunto completo de primera parte | los concedidos | conjunto completo |
| `authn` | text | `delegated` | `password` \| `pairing` | `password` |
| `paired_by` | text NULL | — | quién aprobó el QR | — |
| `device_name`, `device_platform`, `user_agent` | text | — | no verificados, saneados | user agent |
| `created_ip`, `last_seen_ip` | inet NULL | — | si `MUU_SESSIONS_RECORD_IP=1` | ídem |
| `pw_marker` | text NULL | — | `passwd_update` visto al ingresar | ídem |
| `created_at`, `last_seen_at`, `revoked_at` | existentes | | | |
| `revoked_reason` | text NULL | código | código (§6.3) | código |
| `wipe`, `wipe_signaled_at` | bool, timestamptz | — | §5.14 | — |
| `hook_done_at` | timestamptz NULL | — | §7 | — |
| `notice_state` | text | — | `pending` \| `sent` \| `failed` \| `skipped` | — |

Restricciones: `account_id IS NOT NULL OR revoked_at IS NOT NULL` (solo una lápida puede quedar sin cuenta); `kind = 'device'` exige `client_id`, `rt_key_sealed` y `host`; con DPoP obligatorio, también `dpop_jkt`. Índices: único parcial sobre `prev_token_hash`; `(account_id, kind) WHERE revoked_at IS NULL`.

Tablas nuevas: `oauth_clients` (id, metadata jsonb, created_at, last_used_at), `oauth_codes` (hash, vínculos de §5.6, expires_at, used_at, session_id), `oauth_pairings` (§5.17). `delegated_jti` no cambia.

El comportamiento de las sesiones delegadas en el cable **no cambia**: renovar sigue creando una fila nueva (H6). Unificarlo con la rotación en el lugar es limpieza opcional posterior.

### 5.11 Alcances: negar por defecto (A-M10)

| Alcance | Qué concede |
|---|---|
| `urn:ietf:params:oauth:scope:mail` (perfil §10.1) | JMAP core, mail, submission, vacationresponse, sieve, quota; subida y descarga de blobs; EventSource; y las capabilities propias de correo de Muu (`prefs`, `triage`, `filters`). Firma del proxy de imágenes, verificación de reenvío, `/jmap/token`. |
| `https://github.com/GrupoNU/muu/ns/scope/devices` | Listar y cerrar **otras** sesiones del ingreso. Ver y cerrar la propia no lo requiere. |
| `https://github.com/GrupoNU/muu/ns/scope/push` | Reservado para M2 (§7). |
| `https://github.com/GrupoNU/muu/ns/scope/brand-admin` | Rutas de administración de marca. La app oficial **no lo pide**. |

- La tabla de rutas gana el campo `scope` junto a `public`, `tokenScope` y `serviceScope` (`routes.go:39-77`). Una ruta autenticada **sin** alcance declarado se niega a toda sesión con alcances. Un test pinnea el conjunto.
- JMAP: un mapa capability → alcance. El objeto de sesión de una sesión con alcances anuncia solo las capabilities cubiertas; `using` con otra da `unknownCapability`. Una capability nueva sin entrada en el mapa hace fallar un test, no pasa en silencio.
- Un alcance guardado en la fila que este binario no conoce (downgrade) no concede nada.
- Se concede la intersección de lo pedido, lo registrado y lo conocido; la respuesta dice qué se concedió y la app comprueba que le alcanza (perfil §6.2).
- Basic y las sesiones delegadas llevan el conjunto completo de primera parte: su comportamiento no cambia. `offline_access` no se anuncia: el refresh token se entrega siempre.
- Falta de alcance: `403` con `WWW-Authenticate: DPoP error="insufficient_scope"` y `code: insufficientScope`.

### 5.12 Un ingreso, varias cuentas (A-M7)

El modelo: una sesión pertenece a un **ingreso** (el principal que probó su identidad) y da acceso a un **conjunto** de cuentas JMAP que se calcula en cada request. Hoy el conjunto tiene un elemento; nada en el cable lo supone.

- `Identity` gana `Principal` y `Accounts []` (la cuenta de hoy pasa a ser el primer y único elemento) y `Session` (nil para Basic). El dispatcher resuelve el `accountId` de cada método contra `Accounts`; uno que no esté da `accountNotFound`.
- La respuesta de tokens no nombra cuentas. `muu_login` es la dirección del principal, para mostrar. Las cuentas salen de `accounts` y `primaryAccounts` del objeto de sesión JMAP (RFC 8620 §1.6.2).
- La API de dispositivos lista las sesiones **del ingreso**. La señal de borrado (§5.14) borra en la app todo lo de ese ingreso: todas sus cuentas.
- Revocación: revocar por cuenta (§5.13) revoca las sesiones cuyo principal es esa cuenta. Cuando exista compartir, perder el acceso a una cuenta ajena no revoca la sesión: esa cuenta simplemente deja de estar en `Accounts` y el `state` del objeto de sesión cambia.
- *No verificado línea por línea:* cómo valida hoy el dispatcher el `accountId`. La primera rebanada empieza por un test que lo fija antes de tocarlo.

### 5.13 Revocación

Un único punto, generalizando el de hoy (H9): `RevokeSessions(filtro, razón, wipe)`. Después del commit: revoca los tokens cortos de esas sesiones, cierra sus streams SSE, llama al hook de M2 (§7), audita.

Una revocación escrita por **otro proceso** (`muuctl`) vale desde el siguiente request, porque la fila se lee cada vez; cerrar los streams y llamar al hook lo hace el barrido de `muud`, que recorre las filas con `hook_done_at` NULL cada 30 s.

| Suceso | Quién llama | Razón | Borra en el teléfono |
|---|---|---|---|
| La persona cierra un dispositivo desde la web o la app | API de dispositivos | `user_revoked` | sí (por defecto; ver §5.14) |
| La app quita la cuenta | `/oauth/revoke` | `user_signed_out` | lo hace la app sola |
| `muuctl session revoke [-wipe]` | operador | `admin_revoked` | según `-wipe` |
| Suspender la cuenta | `serverRevoker.RevokeAccount` (`cmd/muud/accounts.go:338`) | `account_suspended` | no (la app bloquea el ingreso y muestra el motivo) |
| Borrar la cuenta | ídem | `account_deleted` | sí |
| Deshabilitar (`muuctl account disable`, otro proceso) | el barrido, en ≤ 5 min; mientras tanto cada request ya se rechaza con `disabled` (`auth.go:294`) | `account_disabled` | no |
| Diagnóstico `revoked` de la credencial | `credcheck` (`diagnose.go:411`) | `credential_revoked` | no |
| Cambió la contraseña de la casilla | refresco (abajo) | `password_changed` | no |
| Token superado | §5.8 R4 | `refresh_reuse` | no |
| 90 días sin uso / techo | barrido | `idle_expired` / `max_lifetime` | no |
| Código canjeado dos veces | §5.6 | `code_reuse` | no |

**Qué pasa cuando la contraseña de la casilla cambia en Mailcow.**
- *Hoy:* nada lo detecta (H19). Un usuario de Basic sigue entrando hasta 10 min (H2) y después su contraseña vieja falla. Una sesión delegada no se entera. La app password de Muu es independiente y el sync sigue.
- *Con M1 sin hacer nada más:* una sesión de dispositivo seguiría viva indefinidamente. No es aceptable (T1).
- *Diseño (A-S14):* Mailcow guarda `attributes.passwd_update` y lo actualiza en los tres caminos de cambio de contraseña, solo para casillas con `authsource = 'mailcow'` (§13). Al ingresar se guarda ese valor en `pw_marker`. **En cada refresco**, si hay clave de la API de Mailcow, se lee la casilla (con caché de 5 min por cuenta) y, si el valor cambió, se revocan **todas** las sesiones de dispositivo y de navegador de esa cuenta creadas antes. Latencia máxima: la vida del access token (1 h).
- Si la API no contesta o no hay clave: no se revoca nada (resultado `unknown`, métrica). El modo manual sin clave no detecta cambios; el remedio ahí es "Tus dispositivos". Se documenta en `deploy/README.md`.
- Casillas con proveedor de identidad: Mailcow no actualiza el campo; no hay detección.
- `MUU_SESSIONS_REVOKE_ON_PASSWORD_CHANGE=1` por defecto (D-S2).
- *Verificado en el código fuente de Mailcow, no contra una instalación: spike V-1.*

### 5.14 La señal de borrado remoto

Una sesión revocada **no se borra**: queda como lápida 30 días. Cualquier request que presente un token de esa fila recibe:

En un recurso:
```http
HTTP/1.1 401 Unauthorized
WWW-Authenticate: DPoP error="invalid_token"
Content-Type: application/problem+json
Cache-Control: no-store

{"type":"about:blank","status":401,"code":"sessionRevoked","reason":"user_revoked","wipe":true,
 "detail":"this device no longer has access"}
```
En el endpoint de tokens:
```json
{"error":"invalid_grant","muu_code":"session_revoked","muu_reason":"user_revoked","muu_wipe":true}
```

- La respuesta se da con solo reconocer el token (no exige una prueba DPoP válida): quien tiene el token ya sabe que existía, y exigir la prueba dejaría sin señal a un teléfono con el reloj roto.
- La primera vez que se sirve se graba `wipe_signaled_at`. "Tus dispositivos" muestra **"Señal de borrado entregada el …"** o **"Pendiente: el dispositivo todavía no se conectó"**. El servidor no puede comprobar que el teléfono borró; la interfaz no dice "borrado verificado".
- `wipe` es un booleano aparte de `reason`, para que la app no tenga una tabla de razones (A-M8): razón desconocida se muestra como desconocida; `wipe` ausente es `false`.
- Con `wipe: false` la app cierra el ingreso, conserva lo local cifrado y muestra el motivo con el paso siguiente.
- Pasados los 30 días la lápida se purga y el teléfono recibe un `tokenInvalid` común: la app pide ingresar de nuevo y no borra sola.
- Cuenta borrada: la fila sobrevive por `SET NULL` (A-S13), así la señal llega aunque la cuenta ya no exista.

### 5.15 "Tus dispositivos": API y pantalla

```http
GET /oauth/sessions
```
```json
{"sessions":[
  {"id":"dv_k3J9s0QxT1u2V3w4X5y6Zg","kind":"device","current":false,"state":"active",
   "clientName":"Muu","deviceName":"Pixel de Ana","platform":"android","hardwareBound":true,
   "authn":"password","createdAt":"2026-12-23T14:02:11.000Z","lastSeenAt":"2026-12-23T18:40:00.000Z",
   "lastSeenIp":"203.0.113.24"},
  {"id":"dv_8Hq2…","kind":"device","current":false,"state":"revoked","reason":"user_revoked",
   "wipe":true,"wipeSignaledAt":null,"clientName":"Muu","deviceName":"iPhone","platform":"ios",
   "hardwareBound":true,"authn":"pairing","createdAt":"2026-11-02T09:00:00.000Z","revokedAt":"2026-12-20T10:00:00.000Z"}
]}
```
- `state`: `active` | `revoked` | `expired` | (desconocido ⇒ `unknown`). `platform`: `ios` | `android` | `unknown`. `kind` desconocido se muestra como "otra sesión".
- `POST /oauth/sessions/{id}/revoke` con `{"wipe": true}` → 204, idempotente. Un id ajeno o inexistente → el 404 genérico.
- `POST /oauth/sessions/revoke-others` → `{"revoked": 3}`.
- Lista las sesiones del ingreso, de todos los kinds, activas y lápidas. Un usuario de Basic en la web no aparece como sesión (no lo es); la pantalla lo dice: "Esta pestaña".
- **Pantalla web:** Ajustes → Cuenta → "Tus dispositivos": una fila por dispositivo (nombre, app, "este dispositivo", último uso, "protegido por el chip" o no), "Cerrar sesión" con la casilla "Borrar el correo guardado en ese dispositivo" (marcada), "Cerrar todas las demás", y "Agregar a tu teléfono" (§5.17). Los nombres se muestran como texto, nunca como HTML.
- **En la app** (M5 la construye): la misma API.
- Cerrar otras sesiones no pide volver a escribir la contraseña (un ladrón puede echar a los otros dispositivos del dueño; el dueño vuelve a entrar con su contraseña y lo echa a él).

### 5.16 Aviso de nuevo dispositivo

Al crear una sesión de dispositivo (canje o emparejamiento) la fila nace con `notice_state = 'pending'` **en la misma transacción**. Un trabajador arma un mensaje y lo agrega a Recibidos por IMAP APPEND (`internal/imap/append.go:34`) con la app password sellada.

- Asunto "Nuevo dispositivo con acceso a tu correo"; texto plano y HTML mínimo; idioma de las preferencias de la cuenta (`store/prefs.go:178`), con español e inglés.
- Contenido: nombre que informó el dispositivo y la app (marcados como no verificados), fecha, IP aproximada si se registra, enlace a "Tus dispositivos", y "Si no fuiste vos, cerrá esa sesión y cambiá tu contraseña". **Nunca** pide la contraseña ni enlaza a un formulario de ingreso (T15).
- Headers `Auto-Submitted: auto-generated` y `X-Muu-Notice: new-device`.
- Reintentos con backoff; al quinto fallo `failed` y métrica. Un fallo del aviso **no** impide el ingreso.
- `MUU_NEW_DEVICE_NOTICE=1` por defecto (D-S4).

### 5.17 Emparejamiento por QR

Para quien ya tiene la web abierta. El lado autenticado **muestra**; el teléfono **escanea**.

1. **Web** → `POST /oauth/pairing`. Solo para una identidad que probó contraseña: Basic hoy, sesión `browser` con `authn = password` después. Una sesión delegada o de dispositivo recibe el 404 genérico (T12, T1). Límite: 6 por hora por cuenta.
   ```json
   {"id":"pr_4f…","qr":"https://mail.example.com/pair#v=1&c=9Qm2…","expiresIn":120}
   ```
   El código son 128 bits, de un solo uso, se guarda su hash. Va en el **fragmento**: si alguien escanea con la cámara del sistema, el navegador abre una ruta de la PWA que dice "Abrí Muu y elegí Agregar cuenta → Escanear", y el código no llega a ningún log.
2. **Teléfono** escanea, muestra "Vas a agregar la cuenta de **mail.example.com**" y pide confirmar (un QR pegado en una pared puede apuntar al servidor de otro). Lee la metadata de ese host, se registra, y:
   ```http
   POST /oauth/pairing/claim
   DPoP: <prueba>

   {"code":"9Qm2…","client_id":"mc1_Zq3…","code_challenge":"E9Mel…","device_name":"Pixel de Ana","device_platform":"android"}
   ```
   ```json
   {"matchCode":"47","interval":2,"expiresIn":120}
   ```
   El primer reclamo gana. **Un segundo reclamo anula el emparejamiento para los dos** y la web lo dice: es la huella de un QR copiado.
3. **Web** consulta `GET /oauth/pairing/{id}`, ve "**Pixel de Ana** (Muu) quiere conectarse. Escribí el número de dos dígitos que muestra tu teléfono. **Nunca escribas un número que te dicte otra persona.**" y envía `POST /oauth/pairing/{id}/approve {"matchCode":"47"}`. Un intento: número equivocado ⇒ anulado.
4. **Teléfono** consulta `POST /oauth/token` con `grant_type=https://github.com/GrupoNU/muu/ns/grant/pairing`, `code`, `code_verifier`, `client_id` y prueba DPoP **con la misma clave** del reclamo. Respuestas: `authorization_pending`, `slow_down`, `access_denied`, `expired_token` (vocabulario de RFC 8628 §3.5) o los tokens de §5.7.

La sesión resultante es `kind = device`, `authn = pairing`, `paired_by` = quién aprobó; mismo aviso al buzón, mismo tope de dispositivos. `MUU_PAIRING=1` por defecto. Lo que no cubre (sin proximidad, ingeniería social) está en T10; RFC 10027 es la referencia.

### 5.18 Descubrimiento

**Qué hace la app** con la dirección `ana@example.com` (usa **solo** `example.com`; la parte local no sale del teléfono hasta la página de ingreso):

| Fuente | Qué prueba | Confianza |
|---|---|---|
| PACC: `https://ua-auto-config.example.com/.well-known/user-agent-configuration.json`, validado contra el TXT `_ua-auto-config.example.com` | `protocols.jmap.url`, `authentication.oauth-public.issuer` | TLS bajo el dominio ⇒ autoritativa |
| `https://example.com/.well-known/jmap` (RFC 8620 §2.2, siguiendo redirects) | recurso de sesión | TLS del dominio ⇒ autoritativa |
| SRV `_jmap._tcp.example.com` (RFC 8620 §2.2) | host y puerto | DNS sin autenticar ⇒ autoritativa solo si el destino comparte dominio registrable con `example.com`; si no, **confirmación explícita** |
| Adivinar `mail.example.com`, `webmail.example.com` | — | Último recurso, **siempre con confirmación explícita** mostrando el host |

Para cada host candidato `H` la app: (1) pide `GET https://H/oauth/discovery?domain=example.com`; (2) lee la metadata (§5.2) sin seguir redirects (perfil §2.1) y comprueba que el emisor sea el origen de `H`; (3) muestra host y marca; (4) abre el ingreso. Solo TLS válido, sin opción de continuar sin cifrar.

**El endpoint de confirmación** (`MUU_DISCOVERY=1` por defecto; 30/min por IP; apagado ⇒ 404 genérico):
```http
GET /oauth/discovery?domain=example.com
Host: mail.example.com
```
```json
{"domain":"example.com","status":"here","issuer":"https://mail.example.com",
 "jmapSessionUrl":"https://mail.example.com/.well-known/jmap"}
```
| `status` | Cuándo | Qué más trae |
|---|---|---|
| `here` | Este host declara el dominio; o es un host genérico, ningún host lo declara y la instalación tiene al menos una cuenta de ese dominio | `issuer`, `jmapSessionUrl` |
| `elsewhere` | Exactamente otro host lo declara | `origin` (lo mismo que hoy da `wrongHost`, `hostbinding.go:75-95`) |
| `unknown` | Nadie lo atiende, o dos hosts lo reclaman (conflicto) | nada |

- Recibe **un dominio**. Si el parámetro trae `@`, o no es un dominio (`branding.NormalizeDomain`), `400`. No existe forma de preguntar por una casilla.
- Un valor de `status` que la app no conozca se trata como `unknown` (A-M8).
- Lo que revela: que un dominio usa este Muu y por qué puerta. El registro MX ya dice qué servidor de correo atiende un dominio; esto agrega "y tiene Muu". Es el cambio de postura de §2.2-4 (D-S3).
- Las tres respuestas tardan lo mismo a efectos prácticos (una lectura de la tabla de vínculos en memoria y, para el genérico, una consulta indexada con caché de 60 s).

**Dominio malicioso** (T7): quien controla `example.com` decide adónde van **sus** usuarios; eso es legítimo. Lo que se evita es que un tercero redirija: por eso SRV fuera del dominio y las conjeturas piden confirmación, y por eso la app verifica que el emisor de la metadata sea el origen del host que va a mostrar. Un host hostil que conteste `here` para un dominio ajeno solo logra que la persona vea **su** host y **su** marca antes de escribir nada.

**PACC en el servidor (experimental, `MUU_DISCOVERY_PACC=0` por defecto).** Si el request llega con `Host: ua-auto-config.<dominio>` y el dominio se atiende acá, `muud` sirve el documento con `protocols.jmap.url` y `authentication.oauth-public.issuer`. El operador agrega ese nombre a `MUU_DOMAINS` para que el borde tenga certificado. Queda detrás de un flag porque el borrador no es RFC (§13) y porque el documento describe **todo** el servicio de correo del dominio: uno que solo liste JMAP puede hacer que otro cliente configure menos de lo que el dominio ofrece. *No verificado: el formato exacto del TXT y del `usernameEndpoint`; se pinnean contra el borrador al implementar.*

**`muuctl discovery print-dns <dominio> [-check]`** imprime, para la puerta que atiende ese dominio:
```
; JMAP — RFC 8620 §2.2
_jmap._tcp.example.com.        3600 IN SRV 0 1 443 mail.example.com.

; Redirección en el sitio del dominio (si example.com tiene servidor web):
;   https://example.com/.well-known/jmap  ->  https://mail.example.com/.well-known/jmap

; PACC — draft-ietf-mailmaint-pacc-05 (experimental; requiere MUU_DISCOVERY_PACC=1)
ua-auto-config.example.com.    3600 IN A    <la misma dirección que mail.example.com>
_ua-auto-config.example.com.   3600 IN TXT  "v=UAAC1; a=sha256; d=<digest del documento>"
```
más el documento JSON exacto del que salió el digest. `-check` resuelve los registros publicados y dice cuáles faltan o no coinciden. Sin vínculo para ese dominio, lo dice y sale con error. No escribe nada en ningún lado.

### 5.19 Sesiones largas y la app password sellada

- Una sesión de dispositivo es **autoridad de Muu**, respaldada por la credencial que Muu acuñó para la cuenta (H4), con la contraseña de la persona como puerta de entrada, una vez.
- Si la credencial de Muu deja de servir, el diagnóstico existente decide (ciclo de credenciales §4.3): `revoked` cierra las sesiones (ya cableado, H9); `needs-scope`, `mailbox-inactive` y `unknown` no las cierran y los métodos fallan con su causa.
- **Consecuencia aceptada (A-S15):** si alguien ingresó con una app password y un administrador **borra esa app password** en Mailcow, la sesión del dispositivo sigue viva: Muu no sabe con qué se ingresó. Los remedios son "Tus dispositivos", `muuctl session revoke -account`, y cambiar la contraseña de la casilla (§5.13). Va en `deploy/README.md` con esas tres salidas. Se cierra de verdad en la fase B.
- Rotar la master key no desloguea a nadie: `k_s` se abre con la clave que lo selló y `muuctl key rotate` pasa a re-sellar también `sessions.rt_key_sealed`. La transacción de autorización usa una clave derivada (H20): una rotación de la primaria invalida las páginas de ingreso abiertas en ese momento (10 min), nada más.

### 5.20 Lo que la app debe cumplir (M5 lo hereda)

El servidor no puede forzarlo; la auditoría de la app lo verifica.
1. Guardar el refresh token nuevo **antes** de usar el access token nuevo. Un solo refresco en vuelo por sesión. Ante red caída, timeout o 5xx, reintentar con el **mismo** token; descartarlo solo ante `invalid_grant` o `invalid_client` (perfil §6.4).
2. Clave DPoP P-256 generada en Secure Enclave / StrongBox, no exportable, una por ingreso; si el hardware no está, en el almacén del sistema, y la app lo declara (`hardwareBound: false`).
3. Solo la hoja del sistema (`ASWebAuthenticationSession`; Auth Tab con caída a Custom Tabs). Nunca un webview ni un formulario de contraseña propio.
4. Verificar `state` e `iss` antes de usar el código; nunca mandar un token a un origen distinto del emisor que lo dio (perfil §7.1).
5. Ante `sessionRevoked` con `wipe: true`, sobre TLS válido del host del ingreso: borrar la base local, las claves y los adjuntos de ese ingreso, y confirmarlo en pantalla.
6. No mandar nunca la parte local de la dirección al descubrimiento.
7. Tratar todo código que no conozca como `unknown`: ni éxito ni error fatal.
8. *No verificado:* las consultas SRV y TXT necesitan un módulo nativo (el sistema no las expone a JavaScript) o DNS sobre HTTPS, que le revela el dominio a un tercero. M5 lo decide.

## 6. Cable

### 6.1 Ejemplo de punta a punta

```
1. GET  https://mail.example.com/oauth/discovery?domain=example.com         → status: here
2. GET  https://mail.example.com/.well-known/oauth-authorization-server
3. POST https://mail.example.com/oauth/register                             → client_id
4. (hoja del sistema)
   GET  https://mail.example.com/oauth/authorize?response_type=code&client_id=mc1_Zq3…
        &redirect_uri=com.example.muu%3A%2Foauth%2Fcallback&scope=urn%3Aietf%3Aparams%3Aoauth%3Ascope%3Amail%20…
        &code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256
        &resource=https%3A%2F%2Fmail.example.com&state=xK2…&login_hint=ana%40example.com
        &dpop_jkt=NzbLsXh8uDCcd-6MNwXF4W_7noWXFZAfHkxZsRGC9Xs&device_name=Pixel%20de%20Ana&device_platform=android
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

grant_type=refresh_token&refresh_token=mrt1_AAEC…&client_id=mc1_Zq3…
```
```json
{"token_type":"DPoP","access_token":"mat1_Lp4R…","expires_in":3600,"refresh_token":"mrt1_AAED…",
 "scope":"urn:ietf:params:oauth:scope:mail https://github.com/GrupoNU/muu/ns/scope/devices https://github.com/GrupoNU/muu/ns/scope/push"}
```

La app cierra su sesión:
```http
POST /oauth/revoke

token=mrt1_AAED…&token_type_hint=refresh_token&client_id=mc1_Zq3…        → 200, siempre
```

### 6.2 Reglas de los códigos (A-M8)

- Todo estado viaja como **código estable**. Los textos (`detail`, `error_description`) son para logs, pueden cambiar y la app no los muestra ni los interpreta.
- Los endpoints OAuth usan el `error` del estándar y agregan `muu_code` (snake_case). Los recursos usan `problem+json` con `code` (camelCase, la convención que ya tienen `notProvisioned`, `suspended`, `wrongHost`).
- Un código nunca cambia de significado ni se reutiliza. Se agregan códigos nuevos sin aviso: el cliente trata el que no conoce como `unknown` y se guía por el status HTTP y por `error`.
- Los campos booleanos ausentes valen `false`.

### 6.3 Tabla de códigos

**Endpoints OAuth** (`/oauth/token`, `/oauth/register`, `/oauth/revoke`, `/oauth/pairing/claim`):

| HTTP | `error` | `muu_code` | Significado | Qué hace la app |
|---|---|---|---|---|
| 400 | `invalid_request` | `malformed` | Falta o sobra un parámetro | Error de programación; reportar |
| 400 | `invalid_request` | `dpop_required` | Esta instalación exige DPoP | Idem |
| 401 | `invalid_client` | `client_unknown` | El registro ya no existe | Registrarse de nuevo y reintentar |
| 400 | `invalid_redirect_uri` | `redirect_not_allowed` | Redirect fuera del perfil | Error de programación |
| 400 | `invalid_client_metadata` | `metadata_invalid` | Registro incompleto | Error de programación |
| 400 | `invalid_grant` | `code_invalid` | Código inexistente, vencido, usado, o PKCE/redirect/cliente no coinciden (una sola respuesta) | Empezar el ingreso de nuevo |
| 400 | `invalid_grant` | `token_invalid` | Refresh token irreconocible | Pedir ingreso |
| 400 | `invalid_grant` | `refresh_reuse` | Token superado: la sesión se cerró | Pedir ingreso; avisar "por seguridad" |
| 400 | `invalid_grant` | `session_revoked` | Con `muu_reason` y `muu_wipe` | §5.14 |
| 400 | `invalid_grant` | `session_expired` | 90 días sin uso o techo | Pedir ingreso |
| 400 | `invalid_grant` | `account_unavailable` | Con `muu_reason`: `suspended`, `disabled`, `deleting`, `not_provisioned`, `wrong_host`, `credential_revoked` | Mostrar el motivo; no borrar |
| 400 | `invalid_dpop_proof` | `dpop_invalid` | La prueba no verifica | Regenerar; si persiste, reportar |
| 400 | `invalid_dpop_proof` | `dpop_key_mismatch` | Otra clave que la de la sesión | Pedir ingreso |
| 400 | `invalid_dpop_proof` | `clock_skew` | Reloj del teléfono muy corrido | "Revisá la fecha y la hora" |
| 400 | `use_dpop_nonce` | — | Falta el nonce o venció | Reintentar con `DPoP-Nonce` |
| 400 | `invalid_scope` | `scope_not_granted` | Alcance fuera del registro | Error de programación |
| 400 | `invalid_target` | `resource_not_here` | `resource` no es este host | Error de programación |
| 400 | `unsupported_grant_type` | — | | |
| 400 | `authorization_pending` | — | QR: falta la aprobación | Seguir consultando |
| 400 | `slow_down` | — | QR: consultar más despacio | +5 s al intervalo |
| 400 | `access_denied` | `pairing_denied` | QR: número equivocado o doble reclamo | Mostrar y ofrecer reintentar |
| 400 | `expired_token` | `pairing_expired` | QR: pasaron los 120 s | Idem |
| 429 | `rate_limited` | `rate_limited` | Con `Retry-After` | Esperar |
| 503 | `temporarily_unavailable` | `backend_unavailable` | Store o Dovecot no contestan | Reintentar con backoff; **no** descartar tokens |

**Redirect de autorización** (`error` en la query, siempre con `iss` y `state`): `access_denied` (la página ya explicó), `invalid_request`, `invalid_scope`, `invalid_target`, `server_error`, `temporarily_unavailable`.

**Recursos** (`application/problem+json`):

| HTTP | `code` | Significado | Qué hace la app |
|---|---|---|---|
| 401 | `tokenExpired` | Access token vencido | Refrescar |
| 401 | `tokenInvalid` | Token irreconocible | Refrescar una vez; si falla, pedir ingreso |
| 401 | `sessionRevoked` | Con `reason` y `wipe` | §5.14 |
| 401 | `dpopNonce` | `WWW-Authenticate: DPoP error="use_dpop_nonce"` | Reintentar con el nonce |
| 401 | `dpopInvalid` | La prueba no verifica o falta | Regenerar |
| 403 | `insufficientScope` | La ruta pide un alcance que la sesión no tiene | Ocultar la función |
| 403 | `suspended`, `disabled`, `notProvisioned`, `wrongHost` | Los de hoy, sin cambios | Mostrar el motivo |
| 429 | `rateLimited` | Con `Retry-After` | Esperar |

**Razones de revocación** (`reason` / `muu_reason` / `revoked_reason`): `user_revoked`, `user_signed_out`, `admin_revoked`, `account_suspended`, `account_deleted`, `account_disabled`, `credential_revoked`, `password_changed`, `refresh_reuse`, `code_reuse`, `idle_expired`, `max_lifetime`, y `unknown` para todo lo demás.

**Página de ingreso** (atributo `data-code` del mensaje, para tests y accesibilidad): `invalid_credentials`, `rate_limited`, `backend_unavailable`, `suspended`, `disabled`, `deleting`, `credential_revoked`, `wrong_host`, `too_many_devices`, `expired`, `client_invalid`.

## 7. Contrato con M2

M2 (push) depende de M1 exactamente en esto. Nada de lo que sigue especifica push.

**1. El id de dispositivo.**
- Es `sessions.public_id`: `dv_` + 22 caracteres base64url (16 bytes aleatorios). Opaco, sin relación con el hardware.
- **Estable** durante toda la vida de la sesión: no cambia al rotar tokens ni al refrescar.
- **Único para siempre**: nunca se reutiliza. Volver a ingresar en el mismo teléfono crea **otra** sesión con **otro** id.
- No es secreto, pero solo se le muestra a su dueño (API de dispositivos, respuesta de tokens como `muu_device_id`).
- No es el `deviceClientId` de RFC 8620 §7.2, que lo elige el cliente. M2 puede guardar los dos; el que manda en el servidor es este.
- Para claves foráneas M2 usa `sessions.id` (bigint) con `ON DELETE CASCADE`. **El cascade no alcanza**: una sesión revocada sigue existiendo 30 días como lápida. M2 **debe** actuar por el hook.

**2. Ciclo de vida.**

| Momento | Estado | Lo que M2 puede suponer |
|---|---|---|
| Canje del código o emparejamiento aprobado | nace `active` | Existe la fila; `kind = device` |
| Refrescos | sigue `active` | Mismo id |
| Revocación (cualquier razón de §6.3) | `revoked`, lápida | Se llama al hook; la fila dura 30 días |
| Vencimiento por inactividad o techo | `expired` | El barrido lo detecta en ≤ 5 min y llama al hook con `idle_expired` o `max_lifetime` |
| Purga de la lápida | la fila desaparece | Cascade |

**3. El hook "dispositivo revocado".**
```go
// package session
type DeviceID string

type DeviceRevoked struct {
    Device    DeviceID
    SessionID int64     // sessions.id
    AccountID int64     // principal; 0 si la cuenta ya no existe
    Kind      string    // "device" | "browser" | "delegated"
    Reason    string    // un código de §6.3; M2 tolera los que no conoce
    Wipe      bool
    At        time.Time
}

type RevocationHook interface {
    DeviceRevoked(ctx context.Context, ev DeviceRevoked) error
}
```
- Se llama **después** del commit de la revocación, **al menos una vez**, una vez por sesión (suspender una cuenta con tres teléfonos son tres llamadas). Debe ser **idempotente**.
- Si devuelve error, o `muud` cae antes de llamarlo, un barrido lo reintenta hasta que devuelva nil; M1 lo registra en `hook_done_at`. **Mientras `hook_done_at` es NULL, M2 no puede suponer que sus suscripciones de ese dispositivo estén destruidas**; por eso M2 además comprueba el estado antes de cada envío (punto 4).
- Se llama también para sesiones que nunca tuvieron suscripción. No debe bloquear: M1 le da 5 s.
- Si M2 manda o no un último aviso para que el teléfono se entere antes de destruir la suscripción es decisión de M2. M1 garantiza que el siguiente contacto del teléfono recibe la señal de §5.14.

**4. Lo que M2 puede leer.**
```go
// En un request autenticado:
session.FromContext(ctx) (*Info, bool)   // nil para Basic
// Info: ID DeviceID, SessionID int64, Kind, PrincipalAccountID int64, Host string,
//       Platform string (no verificado), HasScope(scope string) bool

// Fuera de un request (antes de enviar):
ActiveDevice(ctx, sessionID int64) (bool, error)              // lectura indexada
DevicesOfAccount(ctx, accountID int64) ([]Info, error)        // para topes por cuenta
```
- Una suscripción creada bajo una sesión de dispositivo **pertenece a ese dispositivo**. Qué hacer con una creada bajo Basic o delegada lo decide M2.
- A-M7: un dispositivo recibe avisos de **todas** las cuentas del ingreso; M2 no supone una sola.

**5. Alcance.** M1 reserva `https://github.com/GrupoNU/muu/ns/scope/push` y lo concede a la app oficial. M2 declara qué rutas y métodos lo exigen en la tabla de rutas y en el mapa de capabilities (§5.11).

**6. Migraciones.** M1 = `0017`. M2 = `0018` en adelante. `muuctl key rotate` es de M1; si M2 sella algo, lo agrega ahí.

**7. Lo que M1 no promete.** Que el dispositivo esté alcanzable; que `Platform` o el nombre sean ciertos; el orden entre el hook y el momento en que el teléfono se entera; nada sobre el contenido de los avisos.

## 8. Migración de lo existente

- **0017** corre al arrancar, antes de servir, como las demás. Renombra la tabla, agrega columnas (anulables o con default constante: cambio de catálogo), rellena `public_id` (`dv_` + aleatorio), `kind = 'delegated'`, `scopes` = conjunto completo, `authn = 'delegated'`; relaja `issuer` y `absolute_expires_at` a NULL; cambia la FK a `SET NULL`; crea `oauth_clients`, `oauth_codes`, `oauth_pairings`. Las filas son pocas: sub-segundo.
- **Las sesiones delegadas vivas siguen vivas.** Un test de migración lo prueba con una fila real: el mismo `mds1_` autentica antes y después.
- **Los usuarios de Basic no notan nada.** La PWA sigue igual hasta la fase C.
- **`account_audit`** gana acciones `session.*` y `pairing.*`; el comentario de la tabla se actualiza (deja de ser "solo API de cuentas").
- **Vuelta atrás:** la migración `Down` deshace el renombre y borra las columnas y tablas nuevas. Todas las sesiones de dispositivo se pierden (los teléfonos vuelven a ingresar); las delegadas sobreviven. Se documenta en `deploy/README.md` junto con el respaldo previo.
- **Operación:** `deploy/README.md` gana las secciones "Apps en el teléfono" (qué se abre, qué registros DNS conviene publicar, cómo apagar cada cosa) y la tabla de variables de §9; `SECURITY.md` nombra la superficie nueva.

## 9. Configuración

| Variable | Defecto | Qué hace |
|---|---|---|
| `MUU_OAUTH` | `1` | `0`: todo `/oauth/*` y `/.well-known/oauth-*` contesta el 404 genérico |
| `MUU_OAUTH_DPOP` | `required` | `optional` admite clientes del perfil sin DPoP (tokens Bearer, rotación sola) |
| `MUU_OAUTH_ACCESS_TTL` | `1h` | Entre `10m` y `24h` |
| `MUU_DEVICE_SESSION_IDLE` | `2160h` (90 d) | Mínimo `720h` |
| `MUU_DEVICE_SESSION_MAX` | `0` (sin techo) | Techo absoluto |
| `MUU_DEVICE_SESSIONS_PER_ACCOUNT` | `20` | Tope de dispositivos |
| `MUU_OAUTH_CLIENTS_MAX` | `10000` | Tope de registros de cliente |
| `MUU_OAUTH_FAILURE_FLOOR` | `3s` | Piso de tiempo de un ingreso fallido |
| `MUU_OAUTH_ALLOW_HTTP` | `0` | Solo desarrollo |
| `MUU_PAIRING` | `1` | QR |
| `MUU_DISCOVERY` | `1` | Endpoint de confirmación por dominio |
| `MUU_DISCOVERY_PACC` | `0` | Servir el documento PACC |
| `MUU_NEW_DEVICE_NOTICE` | `1` | Aviso al buzón |
| `MUU_SESSIONS_REVOKE_ON_PASSWORD_CHANGE` | `1` | Requiere clave de la API de Mailcow |
| `MUU_SESSIONS_RECORD_IP` | `1` | Guardar IP de creación y de último uso |
| `MUU_SESSION_TOMBSTONE` | `720h` (30 d) | Vida de la lápida |

Sin cambios y con efecto acá: `MUU_TRUSTED_PROXIES` (sin él, todos los límites por IP son un solo balde, `clientip.go:13-25`), `MUU_MASTER_KEY`, `MUU_BRANDING_DIR`, `MUU_DOMAINS` del borde. Un valor fuera de rango **detiene el arranque** con un mensaje que nombra la variable.

## 10. Métricas y auditoría

Sin dependencias nuevas (exporter propio). Etiquetas de conjunto cerrado, nunca host, casilla, cliente ni dispositivo; las constantes se pinnean por test contra `internal/metrics`, como las del outbox.

| Métrica | Etiquetas |
|---|---|
| `muu_oauth_authorize_total` | `result` = ok, invalid_credentials, rate_limited, account, client_invalid, backend |
| `muu_oauth_authorize_floor_exceeded_total` | — |
| `muu_oauth_token_total` | `grant` = code, refresh, pairing · `result` = ok, retry (R2), invalid, reuse, revoked, dpop, backend |
| `muu_oauth_refresh_reuse_total` | — (alertable) |
| `muu_dpop_proof_total` | `where` = token, resource · `result` = ok, nonce, replay, invalid, key_mismatch, skew |
| `muu_oauth_clients` | — (gauge) |
| `muu_sessions_active` | `kind` (reemplaza al gauge de delegadas, `store/delegated.go:136`) |
| `muu_sessions_revoked_total` | `kind`, `reason` |
| `muu_session_hook_pending` | — (gauge; debería ser 0) |
| `muu_session_password_check_total` | `result` = unchanged, changed, unknown |
| `muu_pairing_total` | `result` = approved, denied, expired, double_claim |
| `muu_discovery_total` | `status` |
| `muu_new_device_notice_total` | `result` = sent, failed, skipped |

**Auditoría** (`account_audit`, una fila por suceso, misma transacción cuando hay una): `session.create` (kind, authn, id público, cliente), `session.revoke` (razón, wipe, actor: la casilla, `muuctl`, `system`, o una cuenta de servicio), `session.reuse_detected`, `pairing.approve`, `pairing.deny`. Nunca tokens, códigos, contraseñas ni pruebas. Logs: nunca la query (ya es así, `middleware.go:97-99`), nunca el cuerpo de `/oauth/*`.

**`muuctl`:** `session list [-account a@d]`, `session revoke (-id dv_… | -account a@d) [-wipe]`, `oauth clients list|purge`, `discovery print-dns`.

## 11. Rebanadas

Un commit lógico por criterio. "Mutación" = el cambio nombrado debe poner rojo el test nombrado; se ejecuta de verdad antes de cerrar la rebanada, neutralizando la línea sin romper la sintaxis (práctica de 2026-09-16).

| # | Rebanada | Días |
|---|---|---|
| S0 | Spikes | 3 |
| S1 | Tabla, modelo de sesión, alcances | 5 |
| S2 | Metadata, registro, página de ingreso, código | 6 |
| S3 | Endpoint de tokens, DPoP, rotación | 7 |
| S4 | Recursos: esquema DPoP, host, señal de revocación, SSE | 4 |
| S5 | Revocación por sucesos, hook, barrido, `muuctl` | 4 |
| S6 | API y pantalla de dispositivos, aviso al buzón | 5 |
| S7 | QR | 4 |
| S8 | Descubrimiento | 3 |
| S9 | Gate | 5 |
| | **Total** | **46 días ≈ 7-9 semanas de una persona; 5-6 con S6-S8 en paralelo** |

**S0 — Spikes (bloquean lo que nombran).**
- **V-1** (bloquea A-S14): contra un Mailcow real de las versiones soportadas, `GET /api/v1/get/mailbox/<casilla>` devuelve `attributes.passwd_update`, y cambia al cambiar la contraseña por los tres caminos. Si no: A-S14 pasa a "no detecta" y D-S2 se reabre.
- **V-2** (bloquea §5.4-§5.5): en dispositivos reales, el `303` a esquema privado tras el POST del formulario funciona en `ASWebAuthenticationSession`, Auth Tab, Custom Tabs y con Firefox y Samsung Internet como navegador por defecto, con la CSP de §5.5. Plan B ya diseñado: página de éxito con un enlace "Volver a Muu".
- **V-3** (bloquea §5.7): una prueba ES256 generada con clave de Secure Enclave y de StrongBox desde el proyecto Expo, verificada por un test de Go; qué pasa sin StrongBox.

**S1 — Tabla, modelo, alcances.**
1. La migración conserva las sesiones delegadas vivas (test con una fila real).
2. La suite delegada completa pasa sin tocar sus aserciones de cable.
3. Toda ruta autenticada declara alcance; pin del conjunto.
4. `Identity.Accounts` de un elemento; `accountId` fuera del conjunto ⇒ `accountNotFound`.
5. Capability sin alcance en el mapa ⇒ test rojo.
- **Mutaciones:** quitar el alcance de una ruta ⇒ el pin falla · hacer que la comprobación de alcance devuelva siempre verdadero ⇒ `TestScopedSessionDeniedByDefault` · dejar la FK en CASCADE ⇒ `TestTombstoneSurvivesAccountDelete`.

**S2 — Metadata, registro, página, código.**
1. Metadata de servidor y de recurso válidas por host; emisor = origen; nunca `http`.
2. El 401 de sesión trae los dos desafíos y el cliente de terceros de referencia sigue funcionando.
3. Registro: id determinístico; redirects fuera del perfil rechazados (tabla de casos, `https` incluido); metadata hostil escapada (con caracteres de control y de dirección).
4. Página: sin `<script>`; CSP exacta pinneada; marca por host; idéntica para dirección existente e inexistente (comparación de bytes del cuerpo).
5. Los cuatro fallos de credencial dan la misma respuesta y respetan el piso de tiempo (reloj falso).
6. CSRF: POST sin cookie, con cookie ajena, con `txn` vencido o con `Origin` ajeno ⇒ rechazado, sin tocar Dovecot.
7. Estados de cuenta: solo tras contraseña correcta, cada uno con su `data-code`.
8. El código vence a los 10 min, es de un uso, y un segundo canje revoca la sesión del primero.
9. Las tres listas de rutas (Caddy, service worker, Vite) coinciden con la tabla de `muud`.
10. `/oauth/*` nunca lleva headers CORS, tampoco con `MUU_JMAP_CORS_ORIGINS=*`.
11. `MUU_OAUTH=0` ⇒ 404 genérico byte a byte en todo.
- **Mutaciones:** saltear el piso de tiempo ⇒ `TestSignInFailuresShareTheFloor` · consultar Dovecot antes que el store ⇒ `TestUnprovisionedNeverReachesDovecot` · aceptar `redirect_uri` por prefijo ⇒ `TestRedirectExactMatch` · quitar el chequeo de cookie ⇒ `TestAuthorizeCSRF` · no cargar el presupuesto global ⇒ `TestAuthorizeChargesGlobalBudget`.

**S3 — Tokens, DPoP, rotación.**
1. Cada paso de §5.7 tiene un caso negativo: `alg` none, HS256, RS256, `jwk` con parte privada, punto fuera de la curva, firma ASN.1, `htm`/`htu` equivocados, `htu` con query, sin nonce, nonce viejo, `jti` repetido, `ath` equivocado, clave distinta.
2. Vectores del RFC 7638 para el thumbprint; fuzzing del parser de pruebas (sin pánico, sin cuelgue).
3. Un reinicio simulado invalida las pruebas anteriores.
4. R0-R5, una prueba por regla y una por cada caso de "red mala" de §5.8.
5. Refrescos concurrentes (barrera, como en el ciclo de credenciales AC-2): exactamente una generación avanza; nunca dos refresh tokens distintos para la misma generación.
6. Fallo inyectado en cada paso de la transacción: la sesión queda usable con el token anterior.
7. `muuctl key rotate` re-sella `rt_key_sealed`; los refresh tokens emitidos antes siguen valiendo.
8. `/oauth/revoke` con token vigente cierra; con token superado revoca (R4); siempre 200.
- **Mutaciones:** en R2 emitir un token nuevo en vez del mismo ⇒ `TestLostResponseReturnsSameRefreshToken` · confirmar en un request que falló la autenticación ⇒ `TestFailedRequestDoesNotConfirm` · evaluar DPoP antes que R4 ⇒ `TestSupersededRevokesBeforeProof` · revocar con `mac` inválido ⇒ `TestForgedTokenCannotRevoke` · quitar el `FOR UPDATE` ⇒ `TestConcurrentRefreshSingleGeneration` · saltear el `jti` ⇒ `TestProofReplayRefused` · derivar el esquema de `X-Forwarded-Proto` ⇒ `TestHTUSchemeNeverFromHeader`.

**S4 — Recursos.**
1. `Authorization: DPoP` funciona en toda ruta que hoy acepta Bearer; token atado presentado como Bearer ⇒ rechazado.
2. Sesión de un host presentada en otro ⇒ rechazada, aunque el dominio no esté vinculado a ninguno.
3. Dos identidades en un request ⇒ 400.
4. Sesión válida servida con el presupuesto de su IP agotado.
5. Sesión revocada ⇒ `sessionRevoked` con razón y `wipe`; se graba `wipe_signaled_at` una vez.
6. Tokens cortos atados a la sesión; el stream SSE se cierra al revocar.
7. El uso con éxito confirma la generación (R3).
- **Mutaciones:** quitar la comparación de host ⇒ `TestSessionBoundToHost` · no cerrar streams ⇒ `TestRevocationClosesEventSource` · revocar tokens cortos por cuenta y no por sesión ⇒ `TestRevokedDeviceTokensDieOthersLive` · quitar `ath` ⇒ `TestProofBoundToAccessToken`.

**S5 — Revocación por sucesos.**
1. Suspender, borrar, deshabilitar y el diagnóstico `revoked` cierran las sesiones de dispositivo, con su razón.
2. Cambio de contraseña: marcador cambiado ⇒ revoca las anteriores; API caída ⇒ nada cambia; sin clave ⇒ nada cambia y se dice al arrancar.
3. El hook se llama después del commit, al menos una vez; con el hook fallando, el barrido lo reintenta; con `muud` muerto entre commit y hook, el barrido lo completa.
4. Vencimiento por inactividad detectado en ≤ 5 min, con hook.
5. Purga de lápidas a los 30 días.
- **Mutaciones:** quitar la llamada de `serverRevoker` a las sesiones de dispositivo ⇒ `TestSuspendRevokesDeviceSessions` (el doble de la mitad contraria no alcanza: va contra el cableado real de `cmd/muud`) · no marcar `hook_done_at` solo en éxito ⇒ `TestHookRetriedUntilDone` · revocar con la API de Mailcow caída ⇒ `TestPasswordCheckFailsOpen`.

**S6 — Dispositivos y aviso.**
1. La API lista solo las sesiones del ingreso; id ajeno ⇒ 404 genérico.
2. Cerrar una ⇒ el siguiente request del dispositivo recibe la señal; "cerrar las demás" no cierra la actual.
3. Pantalla: nombres hostiles renderizados como texto; estados "entregada" y "pendiente".
4. La sesión y el aviso pendiente nacen en la misma transacción; el aviso llega a Recibidos (test contra Dovecot real, variable de entorno); funciona en una cuenta de solo lectura.
5. Un fallo del aviso no impide el ingreso.
- **Mutaciones:** filtrar por id sin filtrar por ingreso ⇒ `TestCannotRevokeAnotherLoginsDevice` · crear la sesión sin `notice_state = pending` ⇒ `TestNewDeviceNoticeIsTransactional`.

**S7 — QR.**
1. Solo identidades con contraseña probada crean emparejamientos; delegada y dispositivo ⇒ 404.
2. Un uso; vence a los 120 s; doble reclamo anula; número equivocado anula.
3. El canje exige la clave del reclamo y el `code_verifier`.
4. La sesión nace `authn = pairing` con `paired_by`, con aviso y con tope.
- **Mutaciones:** permitir crear desde una sesión delegada ⇒ `TestDelegatedCannotPair` · aceptar el segundo reclamo ⇒ `TestDoubleClaimKillsPairing` · aprobar sin comparar el número ⇒ `TestApproveRequiresMatchCode`.

**S8 — Descubrimiento.**
1. Las tres respuestas, con y sin vínculos, con conflicto, en host genérico.
2. Un parámetro con `@` o que no es un dominio ⇒ 400; ninguna ruta acepta una casilla.
3. `MUU_DISCOVERY=0` ⇒ 404 genérico.
4. `print-dns`: salida exacta para un dominio vinculado; error sin vínculo; `-check` contra un resolvedor de prueba; el digest es el del documento que `muud` sirve, byte a byte.
- **Mutaciones:** contestar `here` en un host que no declara el dominio cuando otro sí ⇒ `TestDiscoveryRespectsBinding` · aceptar una dirección ⇒ `TestDiscoveryRefusesMailboxes`.

**S9 — Gate.**
Suite de conformidad propia citada cláusula por cláusula (RFC 8252, 7636, 8414, 9728, 9207, 9449, 7591, 7009 y el perfil -08), con los `skip` explícitos y su razón, como la de JMAP. `-race` limpio, lint 0. Auditoría independiente sobre S2-S5 y S7 (plan M14). Prueba en dispositivo real del hito de cierre. Runbook `docs/runbooks/device-session-live-check.md`.

## 12. Decisiones para los mantenedores

| # | Pregunta | Recomendación |
|---|---|---|
| **D-S1** | **¿Con qué dominio se identifica la app?** El identificador de la app en las tiendas y la "dirección de vuelta" que usa al terminar el ingreso se escriben con un dominio propio al revés (por ejemplo `com.example.muu`). **No se puede cambiar después de publicar** sin que todos tengan que reinstalar. | Elegir y registrar el dominio del producto antes de la primera compilación de la app, y usarlo para las dos cosas. Bloquea M4, no M1. |
| **D-S2** | **Si alguien cambia la contraseña de su casilla, ¿se cierran sus teléfonos?** | **Sí.** Es lo que la gente espera y es la salida ante un teléfono robado. Los teléfonos piden la contraseña nueva dentro de la hora. Solo funciona en instalaciones que le dieron a Muu la clave de la API de Mailcow. |
| **D-S3** | **¿Puede cualquiera preguntarle a un Muu "¿atendés el dominio X?"** Hoy no se le dice a nadie sin contraseña. Hace falta para que la app encuentre el servidor escribiendo solo la dirección. Nunca se responde por casillas, solo por dominios. | **Sí**, con un interruptor para el operador que prefiera apagarlo (en ese caso sus usuarios agregan la cuenta con el QR o publicando los registros DNS). |
| **D-S4** | **¿Muu puede dejar un mensaje propio en la bandeja?** Cada vez que un teléfono nuevo entra a la cuenta, aparece un correo "Nuevo dispositivo con acceso a tu correo". Es la primera vez que Muu escribe un mensaje que la persona no redactó. | **Sí**, activado por defecto, con interruptor del operador. |
| **D-S5** | **¿La web cambia su ingreso en esta misma etapa?** Esta pieza deja lista la base para que la web deje de guardar la contraseña en el navegador (pendiente de la auditoría de diciembre). Hacer el cambio ahora suma unas dos semanas y toca a todos los usuarios actuales. | **Después**, como etapa propia inmediatamente a continuación: la app no la necesita, y así un problema en la web no frena al teléfono. |
| **D-S6** | **¿Cuánto dura un teléfono sin usarse antes de pedir la contraseña otra vez?** | **90 días.** Un teléfono en uso no la pide nunca. |

Además, para conocimiento (no requiere respuesta): la épica es más grande que la talla del plan (§11), y por defecto solo entran apps que atan la sesión al chip del teléfono (A-S3).

## 13. Fuentes verificadas

Recuperadas el 2026-12-23 salvo indicación.

| Afirmación | Fuente | Estado |
|---|---|---|
| Perfil: solo esquema privado con punto o loopback; https reclamado "deliberadamente no permitido" (§4.2); registro abierto sin token inicial (§4.1); PRM obligatorio y emisor sin redirects (§2.1); metadata requerida (§3.2); código ≥ 10 min (§5.5); access token ≥ 10 min, recomendado ≥ 1 h (§6.5); rotación con gracia, mismo token en el reintento, superado ⇒ revocar todo, comprobado antes que lo demás (§6.4); refresh sin vencer salvo 30 días sin uso (§6.5); alcance `urn:ietf:params:oauth:scope:mail` y mapa a capabilities JMAP (§10.1, §10.3) | `draft-ietf-mailmaint-oauth-public-08`, 2026-11-18 | **Borrador de WG, Informational, vence 2027-05-22.** Leído por extractos, no entero. `dpop_jkt` no aparece en el texto: lo agrega esta spec desde RFC 9449 §10 |
| PACC: URL `ua-auto-config.{dominio}/.well-known/user-agent-configuration.json`; TXT `_ua-auto-config` con digest; `protocols.jmap.url`; `authentication.oauth-public.issuer`; solo el dominio en la consulta; TLS 1.3 | `draft-ietf-mailmaint-pacc-05`, 2026-12-02 | **Borrador de WG, Standards Track.** Formato exacto del TXT y del `usernameEndpoint`: **no verificado** |
| DPoP: `htu` sin query ni fragmento, normalización recomendada (§4.2-4.3); nonce y `use_dpop_nonce`, nonces distintos para AS y RS, nonce nuevo en un 200 (§8-9); refresh atado a la clave en clientes públicos (§5); `dpop_jkt` (§10); `ath` (§7); Bearer rechazado para token atado (§7.2) | RFC 9449 | Verificado |
| PKCE obligatorio en clientes públicos; refresh con rotación o atado al emisor; redirect por igualdad exacta; no redirigir a un URI no confiable | RFC 9700 §2.1.1, §2.2.2, §4.14.2, §2.1, §4.11.2 | Verificado |
| Agente externo obligatorio; esquema privado en dominio inverso; el https reclamado da identidad garantizada por el sistema; no aprobar sin interacción | RFC 8252 §5, §7.1, §7.2, §8.6 | Verificado |
| `iss` en respuestas y errores de autorización | RFC 9207 §2, §2.4 | Verificado |
| Rutas well-known y validación de `issuer` / `resource` | RFC 8414 §3, §3.3 · RFC 9728 §3.1, §3.3, §5.1 | Verificado |
| SRV `_jmap._tcp`; Basic no recomendado; `deviceClientId` | RFC 8620 §2.2, §8.2, §7.2 | Verificado |
| El callback llega solo a la app que abrió la sesión aunque otra registre el esquema; callback https desde iOS 17.4 | Documentación de Apple, `ASWebAuthenticationSession` | Verificado |
| Los dominios asociados se listan en el entitlement y cada dominio sirve su archivo | Documentación de Apple, "Supporting associated domains" | Verificado. Que la lista quede fija al firmar es inferencia: la página no lo dice con esas palabras |
| El Secure Enclave solo trabaja con claves P-256 | Documentación de Apple, "Protecting keys with the Secure Enclave" | Verificado |
| StrongBox: RSA 2048, AES, ECDSA/ECDH P-256, HMAC-SHA256, 3DES | Documentación de Android, Keystore | Verificado |
| Auth Tab entrega por callback, Chrome 137+, cae a Custom Tabs; https exige Digital Asset Links | Documentación de Chrome, "Auth Tab" | Verificado |
| App Links: hosts declarados en el manifest; comodín solo de subdominios | Documentación de Android, "Add App Links" | Verificado |
| Mailcow actualiza `attributes.passwd_update` al cambiar la contraseña (tres caminos, solo `authsource = 'mailcow'`) y el getter devuelve `attributes` | Código de `mailcow/mailcow-dockerized`, rama `master` (`functions.mailbox.inc.php`, `functions.inc.php`) | Verificado **en código fuente**, no contra una instalación ni contra las versiones soportadas: V-1 |
| Flujos entre dispositivos: códigos cortos y de un uso, confirmación, proximidad como mitigación más fuerte | RFC 10027 (BCP 247) | Verificado por extractos (§6.1.1); el resto de §6.1, no leído |
| RFC 7591, 7009, 7636, 7638, 8628 §3.5, 8707, 6749, 6750 | — | **Citados de memoria, no recuperados hoy.** S9 los cita cláusula por cláusula |
| Chromium aplica `form-action` a los redirects que siguen a un formulario | — | **No verificado**: V-2 |
| Qué headers tapa Caddy por defecto en su log | — | **No verificado**: se filtra explícitamente |

## 14. Ataque al propio diseño

Pasada hostil sobre el borrador. Lo que encontró y ya está corregido arriba:

1. El service worker de una PWA instalada habría servido `index.html` en lugar de la página de ingreso (§5.1).
2. `form-action 'self'` habría bloqueado la vuelta a la app en Chromium (§5.5).
3. Con CORS abierto para JMAP, los endpoints OAuth habrían salido con `Access-Control-Allow-Origin: *` (A-S19).
4. Una sesión delegada de 12 horas podía convertirse en una de dispositivo de 90 días por el QR, escapando a la revocación del emisor (A-S16).
5. Borrar la cuenta habría borrado por cascade la fila que lleva la señal de borrado remoto (A-S13).
6. Cualquiera que conociera un `sid` habría podido cerrar una sesión presentando un token falso (R0: sin `mac` válido no se revoca).
7. El emisor y el `htu` habrían salido de un header que hoy se lee sin comprobar quién lo manda (§5.2).
8. Un reinicio habría vaciado el almacén de `jti` dejando pruebas repetibles (A-S5: clave de nonce por proceso).
9. El código de autorización habría quedado en el log del borde dentro de `Location`, y las direcciones dentro de `login_hint` (§5.1).
10. La página habría sido un oráculo de existencia por tiempo, igual que Basic hoy (§5.5).
11. Los tokens cortos y el stream SSE de un dispositivo revocado habrían seguido vivos hasta 10 minutos o indefinidamente (§5.9).
12. El motivo de un rechazo de cuenta habría viajado en el redirect a cualquier app que reclamara el esquema (§5.5).
13. Evaluar DPoP antes que el reuso habría dejado sin detectar un token superado presentado sin la clave (R4).

**Lo que sigue débil, sin adornos:**

- **App impostora (T5).** No hay identidad de cliente. Todo lo que hay es texto honesto y un aviso. Solo attestation lo cambia, y está diferida.
- **La contraseña sigue siendo phisheable y la ve el borde (T6, T11).** Esta épica no lo mejora; deja el lugar.
- **Ingreso con app password (§5.19).** Borrar esa app password en Mailcow no cierra el teléfono. Es contraintuitivo para un administrador y solo se mitiga con documentación y comandos.
- **Detección de cambio de contraseña (§5.13).** Depende de un campo de Mailcow verificado solo en código, de tener la clave de la API, y falla abierta. En modo manual no existe.
- **La página de ingreso comparte origen con la PWA.** Un XSS persistente en la PWA puede abrir la página en una ventana y leer lo que se tipea. No hay segundo origen por puerta; la contención es la CSP del shell.
- **Android sin Auth Tab.** Otra app puede recibir el redirect y hacer fallar el ingreso (no entrar).
- **QR sin proximidad.** Resiste la foto; no resiste a quien convence a la víctima de tipear un número.
- **Piso de tiempo.** Con Dovecot lento, el fallo real supera el piso y la diferencia reaparece. Se mide, no se elimina.
- **Presupuesto global de fallos.** Sigue siendo un interruptor remoto de los ingresos nuevos (no de los teléfonos ya adentro).
- **Un solo proceso.** Nonces y `jti` en memoria. Es correcto hoy y una deuda el día de las réplicas.
- **El perfil es un borrador.** -08 puede cambiar antes de ser RFC; `muu_*` y el grant de emparejamiento son extensiones propias. Riesgo: una revisión obligada después de publicar la app. Mitigación: todo lo que la app instalada necesita es tolerante a lo desconocido (§6.2).
- **"Borrado remoto" es una señal, no una garantía.** Un teléfono que nunca vuelve a conectarse conserva lo que tenía (cifrado, con la clave en el chip).
- **Tamaño.** 7-9 semanas contra las 2-4 del plan. Lo que se podría sacar para acercarse: PACC en el servidor (S8, 1 día), QR (S7, 4 días; el plan lo trata como atajo) y la pantalla en la app (ya es de M5).
- **Lo no leído.** El perfil y el RFC 10027 se leyeron por extractos; los RFC de la última fila de §13 no se recuperaron. La auditoría independiente debe leer el perfil entero antes de S2.
