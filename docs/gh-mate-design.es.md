# `gh mate`: herramienta de ciclo de vida de ramas, diseño

Estado al 2026-12-08. **Implementado en parte:** las notas de estado de la implementación dicen qué está construido y qué falta.

## 1. Objetivo

Darles a los developers un comando por cada paso del ciclo de vida de una rama en Gitflow: crear la rama,
abrir una PR en draft, mantenerla actualizada, mergearla y limpiar. La herramienta infiere la rama base, el
destino de la PR, la estrategia de merge y las labels a partir del **tipo de rama**. El usuario solo indica el
tipo y un nombre.

**Usuarios:** developers que siguen Gitflow en GitHub.

### Fuera de alcance

- **Hacer cumplir el modelo por sí sola.** Gitflow se sostiene con dos partes, y las dos están en el alcance:
    - **`gh mate` (cliente) guía.** Hace que lo correcto sea lo más fácil. Se puede esquivar con `git` directo, así que por sí sola no puede forzar nada.
    - **GHE (servidor) obliga.** Los rulesets y los checks obligatorios aplican a todos los developers, usen o no la herramienta.
- **Desplegar.** Es tarea de los workflows de deploy de cada proyecto. `gh mate` solo deja el tag y la GitHub Release listos como punto de entrada del deploy.

## 2. Requisitos

| ID | Requisito |
|---|---|
| R1 | Crear la rama con un nombre dado por el usuario, pushearla y abrir una **PR en draft** a su nombre |
| R2 | Inferir del tipo de rama la base, el destino de la PR, la estrategia de merge, las labels y el prefijo del título de la PR |
| R3 | Dejar al usuario en la rama nueva en local, con tracking al remoto |
| R4 | Manejar todo el ciclo de vida: start, status, update, ready, finish, tag, abort, cleanup |
| R5 | Ser idempotente: volver a correr un comando después de una falla parcial lo completa sin duplicar nada |
| R6 | Funcionar contra cualquier host de GitHub (GitHub Enterprise o `github.com`, cuenta de organización o personal) con el login de `gh` que ya tiene el usuario, sin guardar credenciales |
| R7 | Aplicar un único modelo Gitflow, fijo en el código; cada repositorio solo ajusta parámetros (§4) |
| R8 | Validar las PRs en CI con el mismo binario (`gh mate check`), para que el cliente y el servidor nunca se contradigan |
| R9 | Al terminar una `release/*` o `hotfix/*`, crear el tag semver `<servicio>/<versión>` sobre el commit mergeado en la rama principal, y la GitHub Release, dejando todo listo para el deploy |
| R10 | Llevar un `CHANGELOG.md` con las ramas que llegan a producción en cada versión |
| R11 | Registrar cada clon con la cuenta de GitHub que debe usar, y negarse a correr si la cuenta activa de `gh` no es esa, para que un usuario con varias cuentas no se confunda |

## 3. Arquitectura

- **Forma:** una extensión precompilada del CLI `gh` (`gh mate …`) escrita en **Go**. GitHub exige que el repositorio de la extensión se llame `gh-mate`.
- **Librerías:**

    | Necesidad | Librería |
    |---|---|
    | Subcomandos y flags | `spf13/cobra` |
    | API de GitHub/GHE, autenticación y resolución del host | [`cli/go-gh`](https://github.com/cli/go-gh), la librería oficial de GitHub CLI |
    | Prompts y formularios | `charmbracelet/huh` |
    | TUI de pantalla completa (solo `dashboard`) | `charm.land/bubbletea/v2` (la ruta v2 de `charmbracelet/bubbletea`) |
    | Operaciones git | el ejecutable `git` vía `os/exec`, que respeta la configuración, la firma, las credenciales y los hooks del usuario |

- **Todo lo que es de GitHub va por la API** (PRs, labels, refs, tags, releases), con `go-gh`; el ejecutable `gh` no se invoca para eso. Así los tests pueden cubrirlo con un servidor `httptest`. `git` sigue yendo por `os/exec`.
- **Dependencias en la máquina del usuario:** `git` y `gh` 2.x, este último solo como host de la extensión y para el login (`go-gh` reutiliza su token). **No** hace falta Go: los binarios corren de forma nativa en Windows, Linux y macOS.
- **Autenticación:** el `gh auth login` del usuario contra el host de GHE, definido con `GH_HOST` o en la configuración de `gh`. Cada PR y cada rama se crean con la identidad del usuario. El host sale del remoto `origin` del clon, no de `GH_HOST`, y la cuenta tiene que ser la registrada con `gh mate init` (ver §5).
- **Sin estado local:** la herramienta deduce todo del nombre de la rama, de la configuración y de la PR que encuentra por la API de GitHub. No hay nada que pueda quedar desactualizado.
- **Compilación y distribución:**
    - CI compila un binario por sistema operativo y arquitectura con `scripts/build-release.sh` cuando se sube un tag `vX.Y.Z` de `main`, y los adjunta a una GitHub Release de `gh-mate`. Ninguna action de terceros interviene en la publicación.
    - Los usuarios instalan con `gh extension install <org>/gh-mate`, que descarga el binario de su plataforma. Las actualizaciones llegan con `gh extension upgrade mate`.
- **Portabilidad:**
    - `git` y `gh` se resuelven desde el `PATH`.
    - Los mensajes usan solo `\n`.
    - Las rutas se arman con `path/filepath`.

## 4. Modelo y configuración

### Modelo fijo

El modelo de ramas **no es configurable**: es Gitflow, y está escrito en el código de la herramienta.

| Tipo | Sale de | PR hacia | Merge | Prefijo del título | Label |
|---|---|---|---|---|---|
| `feature/*` | `develop` | `develop` | squash | `feat` | |
| `bugfix/*` | `develop` | `develop` | squash | `fix` | |
| `chore/*` | `develop` | `develop` | squash | `chore` | |
| `release/*` | `develop` | rama principal | merge | `release` | `release-type/<incremento>` |
| `hotfix/*` | rama principal | rama principal | squash | `fix` | `release-type/patch` |
| `automated/*` | (lo crea `gh mate tag`) | `develop` | merge | | |

Toda PR que no esté en esta tabla es inválida. Por ejemplo, una `feature/*` hacia la rama principal. A la rama principal
solo entran `release/*` y `hotfix/*`: `develop` nunca es la cabeza de una PR, y su trabajo llega a través de una release.

`merge` se traduce al parámetro `merge_method` de la API de merge de PRs: `squash` usa `squash`, y `merge` usa
`merge`, que crea un commit de merge, el equivalente de `--no-ff`.

Los nombres cumplen `^[a-z0-9][a-z0-9.-]*$` y la rama completa (`<tipo>/<nombre>`) tiene como máximo 63
caracteres. Ambos son **constantes del modelo, escritas en el código**: no se configuran ni en `.gh-mate` ni en
ningún otro lado.

**Nombres libres:** no se exige ninguna clave de tarea; vale cualquier nombre que cumpla el patrón.

### Parámetros por repositorio

El archivo `.gh-mate`, en la raíz del repositorio, guarda **solo lo que cambia de un repositorio a otro**,
nunca reglas del modelo. Usa **sintaxis de git config**, así que se lee con `git config -f .gh-mate` sin un
parser de YAML. Es opcional: si no existe, valen los valores por defecto.

```ini
[mate]
    main = main            # o master; por defecto, main

[services]                 # solo en monorepos; sin esta sección, una sola versión para todo el repositorio
    list = billing mailController reportworker

[service "billing"]        # opcional: la carpeta de un servicio de la lista, usada por el changelog
    path = services/billing

[commits]                  # opcional; sin esta sección, los mensajes son libres
    convention = conventional
```

Con `commits.convention`, los commits son `tipo(ámbito)!: descripción` con cualquier tipo, y el título de una PR que se
mergea con squash (feature, bugfix, chore, hotfix) empieza por el prefijo de su tipo. `start` escribe el título, `check`
valida título y commits (reglas `title` y `commits`), `finish` hace el squash con ese título, y `gh mate commit-msg`
aplica la misma regla desde el hook de git, donde además rechaza cualquier commit en `main`, `master`, la rama principal configurada y `develop`, merges incluidos.
Un valor desconocido es un error. Las releases y las PRs de sincronización se mergean y no se validan; una PR con 100
commits o más es un error, no un pase.

Una sección `[service "<nombre>"]` solo admite `path`, una vez, para un servicio de la lista (comparado sin distinguir
mayúsculas). La ruta es relativa, de hasta 200 caracteres, con partes formadas por `A-Z a-z 0-9 . _ -` que no empiezan
por `-`, sin partes `.` o `..` y sin `/` final. Cualquier otra cosa en esa sección es un error: ignorarla daría al
servicio todas las PRs.

Los matices que se definan más adelante se agregan aquí como parámetros, no como reglas nuevas.

### Única fuente de verdad

Las reglas viven en **un solo lugar: el binario de `gh mate`**.
- **En la terminal del developer**, `gh mate` las usa para guiar: elige la base, el destino, la estrategia de merge y las labels.
- **En CI**, el check obligatorio corre el mismo binario con `gh mate check`, que valida la PR con ese mismo código. La GitHub Action que lo ejecuta se publica desde el repositorio `gh-mate`.

Para cambiar una regla, se publica una nueva versión de `gh mate`. La herramienta y el servidor la aplican igual porque son el mismo código. Los repositorios fijan la versión de la Action, así que una regla nueva llega a cada uno con una PR revisada, nunca en silencio.

- **Seguridad:**
    - `gh mate check` lee `.gh-mate` desde la **rama destino** de la PR, nunca desde la rama de la PR. Si no, una PR podría cambiar los parámetros con los que se valida a ella misma.
    - El check debe ejecutarse como **workflow obligatorio definido a nivel de organización** (ruleset con "Require workflows to pass"), no como un archivo `.github/workflows/` del propio repositorio. Si el workflow vive en el repositorio, una PR puede modificarlo o borrarlo y el check deja de validar. Que la versión de GHE soporte esta función está por verificar (§10). Mientras no se confirme, el respaldo mínimo es proteger `.github/workflows/` con `CODEOWNERS`.

## 5. Comandos

### `gh mate init [--login <cuenta>] [--develop] [--hook] [--conventional] [--ci] [--protect]`

Registra el clon con el host, el repositorio y la cuenta de GitHub que debe usar. Un usuario puede tener varias
cuentas con sesión en `gh`, y la cuenta activa puede no ser la que corresponde a este repositorio.

- **Registro:** guarda `gh-mate.host`, `gh-mate.login` y `gh-mate.repo` en la configuración **local** del clon (`.git/config`), nunca en `.gh-mate`, que se commitea y es de todo el equipo, mientras que la cuenta es de cada persona.
- **Sin adivinar la cuenta:** hay que pasar `--login <cuenta>`, o confirmar la cuenta activa cuando se pregunta. Sin terminal y sin `--login`, falla. Si `--login` no es la cuenta activa de `gh` en ese host, falla y sugiere `gh auth switch --hostname <host> --user <cuenta>`.
- **Obligatorio:** todos los comandos, salvo `init` y la ayuda, se niegan a correr si el clon no está registrado.
- **Verificación en cada ejecución:** antes de cada comando se comprueba que `origin` siga apuntando al host y al repositorio registrados, y que la cuenta activa de `gh` en ese host sea la registrada (se pregunta a la API quién es el dueño del token, así que también cubre `GH_TOKEN`). Si no, el comando no corre y explica qué hacer.
- **Identidad visible:** cada comando imprime `gh mate: <host> · <repo> · as <cuenta>` por stderr.
- **Volver a registrar:** correr `init` de nuevo reemplaza el registro.
- **CI:** `gh mate check` en GitHub Actions no usa el registro, porque ahí no hay una cuenta de usuario sino el token del job (§5, `check`). Es el único comando exento.

**Configuración del repositorio.** Tras registrar, `init` ofrece cada paso que falte; en una terminal pregunta y fuera
de ella necesita el flag. `--develop` crea `develop` en origin desde la rama principal (`main`, o `master`, que entonces
se declara en `.gh-mate`) con un lease vacío, así que una existente nunca se mueve. `--hook` instala el hook
`commit-msg` del clon, sin reemplazar ninguno y sin escribir en un `core.hooksPath` configurado. `--conventional` fija
`commits.convention`. `--ci` escribe `.github/workflows/gitflow.yml` con la action fijada al commit del que se compiló
el binario; una compilación que no lo conoce con exactitud no escribe nada. El clon no es de confianza: nada se escribe
a través de un symlink. Los archivos escritos llegan al repositorio mediante una PR. Un repositorio público no recibe el
workflow mientras el repositorio de la action no sea público, porque el check fallaría en toda PR. La rama principal
tiene el check recién cuando una release le lleva el workflow: hasta entonces una PR de hotfix hacia ella no se
verifica, y `init` lo avisa.
`--protect` protege la rama principal y `develop`: PR obligatoria (sin aprobaciones), administradores incluidos, sin force
push ni borrado. El check solo se exige en una rama que ya tiene el workflow tal como lo escribe `init`, y si ese workflow
ya ha terminado con éxito en el repositorio, porque un check que nunca informa bloquea toda PR y el archivo por sí solo no
demuestra que pueda ejecutarse. La API reemplaza la regla completa, así que una existente nunca se toca. Si el plan o los permisos lo impiden, `init`
dice que las reglas son solo orientativas; cualquier otro fallo es un error.

### `gh mate start <tipo> <nombre en palabras> [--title <t>] [--branch-only]`

Para iniciar una línea de soporte, una rama de mantenimiento de una versión vieja: `gh mate start support [<servicio>] <línea>`, donde la línea es `MAJOR.MINOR` (`1.2`). Publica `support/<línea>` (`support/<servicio>-<línea>` en un monorepo) en `origin` sobre el commit del último tag de la línea (`<línea>.*`, `<servicio>/<línea>.*`), leyendo el commit de un tag anotado y no el objeto tag. No abre una PR y nunca toca el clon; una rama que ya existe se conserva si contiene ese tag y se rechaza si no, y una línea sin tag se rechaza. Una rama `support/*` nunca es el head de una PR (`check` lo dice). Un arreglo para ella es un hotfix sobre esa línea, iniciado con `--on support/<línea>`: el hotfix sale de la rama de soporte de `origin`, su PR va hacia ella y su versión es el siguiente patch de esa línea solamente (`1.2.x`), nunca del último tag del repositorio. `--on` es solo para hotfixes, y la línea debe pertenecer al servicio del hotfix; una línea que no existe en `origin` se rechaza con el comando que la crea. `check` acepta una PR de hotfix cuya base es una línea de soporte (y ninguna otra clase de PR; con varios servicios la línea debe ser la del servicio de la etiqueta), y `status`, `update` y `abort` toman la línea, y no la rama principal, como base y destino de ese hotfix. `finish` te deja en la línea; `tag` etiqueta el merge commit con el siguiente patch de la línea (`1.2.x`, con `LatestIn`, nunca el último tag del repositorio), publica la GitHub Release sin convertirla en la última del repositorio (`make_latest: false`) y no abre una PR de sync, porque una línea de soporte no tiene un camino automático de vuelta a `develop` y `main`: dice que llevar el arreglo allí depende de vos. Con `--json`, `tag` agrega `sync_by_hand` (true en este caso, con `sync_pr` null); el esquema sigue siendo 1. La línea lleva el check de CI del tag del que se cortó, y el check que corre en una PR de hotfix es el de su merge con la línea: una versión anterior a las líneas de soporte rechaza el hotfix (regla `target`), así que `start support` lo avisa cuando ese workflow usa la action, y el pin se actualiza en la primera PR de hotfix. Cuando `update` resuelve un conflicto de `CHANGELOG.md` de ese hotfix, la sección conserva el siguiente patch de la línea.

Para iniciar una release: `gh mate start release <servicio> <major|minor|patch|auto>`. Con `auto`, el incremento es la decisión más alta de los PRs mergeados en `develop` desde el último tag (ver `finish`). El PR se titula `RELEASE vX.Y.Z` (`RELEASE <servicio> vX.Y.Z`) salvo que `--title` diga otra cosa.
En un monorepo (varios servicios), un hotfix nombra primero su servicio: `gh mate start hotfix <servicio> <nombre en palabras>`.

1. **Valida la entrada:**
    - que el tipo sea uno de los de la tabla del §4;
    - que de las palabras salga un nombre que cumpla el patrón del §4 (ver abajo);
    - que el árbol de trabajo esté limpio.
2. Ejecuta `git fetch origin <base>`.
3. **Si la rama ya existe** en local o en el remoto, la retoma: hace checkout, configura el tracking y salta al paso 6. El push es idempotente: si la rama ya estaba en el remoto, no hace nada, y si solo estaba en local, la sube.
4. Ejecuta `git switch -c <tipo>/<nombre> origin/<base>`.
5. Crea un commit vacío, `git commit --allow-empty -m "chore: start <tipo>/<nombre>"`, que respeta la configuración de firma del usuario. GitHub rechaza una PR sin commits entre head y base. Con merge squash (`feature`, `bugfix`, `chore`, `hotfix`), este commit desaparece. Con merge `--no-ff` (`release`, `automated`), **queda en el historial** de la rama destino. Es un costo aceptado: es un commit vacío y solo aparece en esos tipos.
6. Pushea con `git push -u origin <tipo>/<nombre>`.
7. **Si la rama no tiene PR**, crea la PR por la API (`POST /repos/{owner}/{repo}/pulls` con `draft: true`, base `<destino>` y head `<rama>`). Define:
    - el título, que es el nombre tal como se escribió, o el valor de `--title`;
    - el cuerpo a partir de la plantilla de PR;
    - la `label` del tipo, si tiene.
8. Muestra la rama, la URL de la PR y el siguiente comando sugerido.

**Del texto a la rama:** `gh mate start feature/crear sistema login` (o `start feature crear sistema login`) crea `feature/crear-sistema-login` y una PR en draft titulada `Crear sistema login`. La rama va en kebab-case y sin acentos; si pasa de 63 caracteres se corta en una palabra, y el título queda completo.

**`--branch-only`:** crea solo la rama local, sin commit, push ni PR. Repetir el comando sin el flag abre la PR. No aplica a releases.

**Para `release`:**
- La herramienta lee el último tag `<servicio>/*` y calcula la siguiente versión según el incremento. La primera versión de un servicio sin tags es una pregunta abierta (§10).
- La rama se llama `release/<servicio>-<versión>`, por ejemplo `release/billing-1.5.0`. El servicio va **en minúsculas** en el nombre (`release/mailcontroller-1.5.0`), porque el patrón del §4 no admite mayúsculas. En el tag `<servicio>/*` y en la lista de `.gh-mate` conserva su nombre original (`mailController`), y `check` compara sin distinguir mayúsculas.
- La PR lleva la label `release-type/<incremento>`.
- **El nombre de la rama es informativo, no la fuente de la versión.** Al mergear, CI calcula la versión a partir de la label y del último tag, no del nombre. Si otra release entra antes, el nombre queda desactualizado y `gh mate check` falla (ver abajo) en lugar de dejar que se publique una versión distinta de la anunciada.
- Actualiza el `CHANGELOG.md` en la rama con un commit (ver *Registro de cambios* más abajo).

**Para `hotfix`:**
- Con cero o un servicio no lleva argumento de servicio. Con varios, la PR recibe la label `service/<nombre>` además de `release-type/patch`; el nombre de la rama no lleva el servicio. Si la PR abierta de esa rama nombra otro servicio, `start` se detiene.
- Cuando la PR ya existe, commitea y pushea la sección del `CHANGELOG.md` de la siguiente versión patch (ver *Registro de cambios* más abajo).

**Salida JSON (probada con tests):** `--json` deja stdout para un solo documento y manda el progreso a stderr: `schema` (`1`), `dry_run`, `kind`, `branch`, `base`, `target`, `branch_only`, `resumed` (la rama ya existía; `null` en un dry run, salvo en `support`, que lo sabe), `pull_request` (`number`, `url`, `draft`, `created`; `null` con `--branch-only`, en un dry run y cuando no se pudo abrir la PR), `version`, `previous_tag`, `service` y `auto_reason` (de una release o un hotfix, si no `null`) y `warnings` (las notas sobre el changelog). Una parada antes de que exista la rama no imprime nada en stdout; después, el documento se imprime aunque falle un paso posterior, y el código de salida y el error dicen qué comando termina el trabajo.

**Estado de la implementación de `start` (2026-12-06, verificado en `github.com`):**
- **Hecho:** los pasos 1 a 8 para `feature`, `bugfix`, `chore`, `hotfix` y `release`, idempotentes (retoma una rama local, una rama solo remota, un push que falló, una PR que falló y una rama sin el commit vacío). El título es el nombre que escribe el usuario (`Crear sistema login`) y `release: <servicio> <versión>`. La PR siempre se crea en draft, con la label del tipo.
- **Dónde lee `.gh-mate`:** de la rama `develop`, porque hace falta antes de saber cuál es la rama principal. `check` lo lee de la rama **destino** de la PR; las dos copias convergen con las PRs `automated/sync-*`.
- **Árbol limpio:** solo cuentan los cambios en archivos **versionados**; los archivos sin seguimiento no impiden cambiar de rama.
- **Release sin tag previo:** falla y no crea nada, porque la primera versión es una decisión abierta (§10). Hay que crear el primer tag a mano.
- **Credenciales:** `gh mate` usa el token de `gh` para la API, pero `git push` usa las credenciales de `git`. Si falla, ejecuta `gh auth setup-git` o usa un remoto SSH; el comando se puede repetir.
- **Formulario interactivo (2026-12-08):** ver *Modo interactivo*. Solo recoge los argumentos, así que la validación, `--title`, `--branch-only` y `--dry-run` funcionan igual que al escribirlos. Un `--title` que contradice el tipo ya escrito (un título `fix:` en una feature) se rechaza antes de abrir el formulario, porque ningún nombre lo satisfaría.
- **Plantilla de PR (2026-12-08, solo con tests):** el primer `pull_request_template.md` (o su nombre en mayúsculas) de `.github/`, la raíz o `docs/` de la rama destino es el cuerpo de la PR; un release conserva encima su línea de versión. Una plantilla que no se puede leer detiene el comando antes de escribir nada. No se lee la carpeta `PULL_REQUEST_TEMPLATE/` de varias plantillas.
- **Base equivocada (2026-12-08, solo con tests):** no se retoma una rama existente que lleva commits de la otra base (`develop` para un hotfix, la rama principal para el resto) que su base no tiene; el error dice si los lleva la copia local o la de origin. También se rechaza una feature que haya mergeado la rama principal antes de que la sincronización llegue a `develop`. Un release no se comprueba: `update` le mergea la rama principal.
- **Pendiente:** si la label `release-type/*` no existe en el repositorio, el comportamiento de GitHub al añadirla no está verificado.

### `gh mate status`

Muestra, para la rama actual:
- el tipo, la base y el destino;
- el número de la PR, su estado (draft o lista) y su URL;
- el resumen de checks, los checks requeridos que faltan o no pasaron y el estado de la revisión;
- los commits adelante y atrás respecto de `origin/<destino>`;
- un aviso si la PR es una `release/*` o `hotfix/*` ya mergeada y su tag todavía no existe.

**Salida JSON (probada con tests):** `--json` imprime los mismos datos como un solo documento en stdout. `schema` vale `1`; las claves son `branch`, `pull_request`, `checks`, `review`, `position`, `tag` y `warnings`. Una clave nunca desaparece (lo desconocido es `null`, las listas van vacías) y agregar una clave no cambia `schema`; renombrar o quitar una sí. Si algo no se puede leer, stdout queda vacío y el comando falla. El texto que viene de afuera pasa por la misma limpieza que la salida de texto antes de codificarse, porque `encoding/json` deja pasar algunos caracteres de control (U+0080 a U+009F). Los demás comandos todavía no tienen `--json`.

**Estado de la implementación de `status` y `ready` (2026-12-06, probado en GitHub real):**
- **`status`** solo lee. Muestra el tipo, la base y el destino; la PR (draft, lista o mergeada) con su URL; los checks (`N passed, N failed, N running`, contando check runs y estados de commit) y, debajo, cada check requerido del destino de la PR que falta o no pasó (como en `finish`); la decisión de revisión; y los commits por delante y por detrás de `origin/<destino>` (hace un `fetch` del destino; si falla lo dice y sigue). Los commits se muestran también con la PR mergeada, y aunque fallen las consultas de checks, reglas o revisiones (en ese caso termina con error). En una rama fuera del modelo explica la forma `<tipo>/<nombre>`. Si la PR es un `release/*` o `hotfix/*` ya mergeado, avisa mientras el tag no exista y dice qué ejecutar. Una rama compartida (`develop` o `support/*`) no tiene base ni destino: el texto lo dice, `--json` da `null` y no se compara la posición.
- **`ready`** usa la mutación GraphQL con el mismo token que verificó la cuenta; el id de la PR viaja como variable, nunca dentro del texto de la consulta. Una PR que ya está lista no se toca. `gh mate finish` ya no remite a este comando por error: el aviso de draft ahora dice "márcala como lista".
- **Cada check (2026-12-08, solo con tests):** debajo del recuento, `status` lista cada check run y estado de commit con su resultado (`passed`, la conclusión o `running`). No lista todas las PRs del usuario (eso es `gh mate dashboard`).

### `gh mate update [--rebase|--merge]`

Trae a la rama lo último de `origin/<destino>`.

- **Por defecto:** rebase mientras la PR está en draft, y merge una vez que está lista para revisión, para no reescribir el contexto de los reviewers.
- **Después de un rebase:** pushea con `--force-with-lease`, y solo al nombre de su propia rama. Nunca hace force push a `develop` ni a `main`.
- **Ante un conflicto:** se detiene y explica cómo continuar (`git rebase --continue`) o abortar.

**Salida JSON (probada con tests):** `--json` deja stdout para un solo documento y manda el progreso a stderr: `schema` (`1`), `dry_run`, `branch`, `target`, `action` (`up_to_date`, `rebased`, `merged`, `would_rebase`, `would_merge`), `unpushed` (commits que origin no tiene) y `warnings`. Cualquier fallo, un conflicto incluido, no imprime nada en stdout: el error ya dice cómo seguir.

**Estado de la implementación (probado con tests):** necesita una PR abierta que vaya al destino de su tipo. Si la rama de `origin` tiene commits que el clon no tiene, se detiene sin cambiar nada. El merge usa el mensaje `chore: merge <destino> into <rama>`. Una release siempre se actualiza con merge, y una rama con commits de merge nunca se rebasa. Se niega en `develop`, con cambios sin commitear o con un rebase o merge a medias.

### `gh mate ready`

Marca la PR en draft como lista para revisión. La API REST no lo permite; usa la mutación GraphQL `markPullRequestReadyForReview`.

**Salida JSON (probada con tests):** `--json` imprime `schema` (`1`), `pull_request` (`number`, `head`, `base`, `url`), `action` (`marked_ready`, `already_ready` o, con `--dry-run`, `would_mark_ready`) y `ready` (`false` tras un dry run). Como en `check`, una lectura fallida no imprime nada en stdout y sale con error, y el texto que viene de fuera pasa por `Sanitize`.

### `gh mate dashboard`

Una pantalla con las ramas locales del modelo y las PRs abiertas de la cuenta registrada en este repositorio: para cada una, su estado (sin PR abierta, draft o lista), sus checks, con los requeridos que no se cumplen, y su revisión. Con teclas ejecuta `ready`, `update`, `finish` y `abort`.

| Tecla | Acción |
|---|---|
| arriba / abajo, `k` / `j` | Moverse |
| `r` | `ready --pr <n>` |
| `u` | `update`, solo en la rama activa |
| `f` | `finish --pr <n>`, después de una `y` |
| `a` | `abort`, solo en la rama activa, después de una `y` |
| `g` | Volver a leer la lista |
| `q`, Esc, Ctrl-C | Salir |

**Estado de la implementación (2026-12-08, probado con una API falsa, todavía no en `github.com`):**
- **Mismo camino de código:** una tecla cierra la pantalla y ejecuta el comando como si se hubiera escrito, así que la cuenta se vuelve a verificar y las guardas y la salida son las del comando. Después de Enter la pantalla vuelve y lee de nuevo.
- **Confirmación:** solo `y` sigue adelante; cualquier otra tecla cancela. Nunca se pasan `--unreviewed`, `--no-checks` ni `--yes`, así que `abort` sigue diciendo qué se perdería y hace su propia pregunta.
- **Rama activa:** `update` y `abort` se rechazan en otra fila, indicando el `git switch` a ejecutar; el panel no cambia de rama por ellos. Si la rama cambió después de leer la lista, no se ejecuta nada. `finish` lleva el clon al destino como siempre.
- **Lista:** una rama local muestra su PR abierta aunque la haya abierto otra persona. También se listan tus PRs cuya rama no está en el clon o vive en un fork. No se buscan las PRs mergeadas ni cerradas.
- **Lecturas fallidas:** se muestran como errores; si no se puede leer la lista de PRs, las ramas locales dicen `PR unknown`. Más de 1000 PRs abiertas es un error.
- **Terminal:** stdin y stdout tienen que ser una terminal; si no, falla y remite a `status`.
- **Texto hostil:** los caracteres no imprimibles que vienen de la API o del repositorio se reemplazan y los textos largos se cortan.

### `gh mate finish`

1. Verifica que la PR no esté en draft, que los checks estén en verde y que la revisión esté aprobada. Si falta algo, se detiene y lo lista.
2. Mergea la PR por la API con el `merge_method` del tipo y borra la rama remota. Las reglas del servidor siguen aplicando.
3. Cambia a `<destino>` y lo adelanta (fast-forward), o a `develop` en el caso de un hotfix; después borra la rama local.
4. Para `release` y `hotfix`, ejecuta `gh mate tag` automáticamente. Si falla, el merge ya está hecho: lo informa y el usuario repite `gh mate tag`.

**Estado de la implementación de `finish` (2026-12-06, probado con tests y contra GitHub real):**
- **Antes de mergear** valida las reglas del modelo (las mismas que `check`), que no sea draft, que ningún check haya fallado ni esté en curso (check runs y estados de commit), que nadie haya pedido cambios y que haya una aprobación del commit de cabeza hecha por un owner, miembro o colaborador (una aprobación de un commit anterior, o de cualquier otra persona, no cuenta; un cambio pedido bloquea venga de quien venga). Si falta algo lo lista y **no escribe nada**. Una lista de checks o de reviews que no cabe en una página es un error, nunca un pase.
- **Una PR con conflictos** se informa como tal, con `gh mate update` como salida. GitHub no ejecuta CI para ella, así que `finish` no dice que se espere. Mientras GitHub no haya calculado el estado, no se asume nada.
- **Un commit sin ningún check detiene el merge:** puede que CI todavía no los haya registrado. `--no-checks` lo permite, para repositorios sin CI; nunca salta un check fallido, en curso o requerido. Un check no requerido que se registra tarde, cuando otros ya pasaron, no se detecta.
- **`--unreviewed`** permite mergear sin aprobación, para repositorios que no la exigen. Nunca salta un cambio pedido. Es una decisión mía pendiente de confirmar: el diseño dice "la revisión esté aprobada" y esto lo mantiene por defecto.
- **El merge va atado al commit revisado** (`sha` de la cabeza). Si la rama se movió después de los checks, GitHub lo rechaza.
- **Solo ramas del propio repositorio:** una PR desde un fork se rechaza, y `develop` nunca se mergea ni se borra.
- **Impacto en la versión (probado con tests):** `--major`, `--minor`, `--patch` y `--no-bump` dicen cuánto mueve el merge a la próxima release. Como máximo uno; solo para un PR `feature`, `bugfix` o `chore` (en uno `hotfix` o `release` es un error). El valor por defecto sigue el tipo de rama: `feature` minor, `bugfix` y `hotfix` patch, `chore` nada (no existe un tipo `docs`; la documentación va como `chore`). Con un flag, el PR recibe la label `bump/<nivel>` antes del merge y no se mergea nada si la label no se puede escribir; un flag que contradice una label `bump/*` que el PR ya tiene se rechaza, porque ganaría la label más alta. Sin flag no se escribe nada: `finish` dice `Release impact: ...` y el valor por defecto se aplica al crear la release, así que una llamada sin flags no hace ninguna petición nueva. `start release ... auto` toma la decisión más alta de los PRs desde el último tag (el mismo conjunto del changelog, leído de `origin/<base>`); solo cuentan las cuatro labels exactas, cualquier otra se ignora. Una release es un PR que `abort` puede cerrar, así que un incremento equivocado cuesta un comando.
- **Salida JSON (probada con tests):** `--json` deja stdout para un solo documento y manda el texto de progreso a stderr: `schema` (`1`), `pull_request` (`number`, `head`, `base`, `url`), `merged`, `dry_run`, `merge_method`, `release_impact` (`level`, `label_written`), `remote_branch_deleted`, `tag`, `local` (`on_target`, `branch_deleted`) y `warnings`. Una parada antes del merge no imprime nada en stdout y sale con error, como en `check`. Tras el merge el documento se imprime siempre, porque nada se deshace: los avisos (los que van a stderr) están en `warnings`, y un tag fallido además es un error, con `tag` en `null`. El texto que viene de fuera pasa por `Sanitize`.
- **Un solo repositorio:** todos los comandos rechazan un clon cuyo `origin` haga push a otro repositorio.
- **Desde el merge nada se deshace.** La rama remota se borra con `--force-with-lease` sobre el commit mergeado: si alguien le pusheó después, se conserva. Si falla el borrado es un aviso. Si falla `tag`, el error dice que ya está mergeada y que hay que ejecutar `gh mate tag --pr <n>`.
- **Local:** si el clon está en esa rama y limpio, cambia al destino (`develop` tras un hotfix) y lo adelanta con `--ff-only`; si tiene cambios sin commitear se queda en la rama y avisa. Desde otra rama no cambia de sitio. En los dos casos borra la copia local, pero únicamente si su punta es la que se mergeó; si tiene commits sin mergear la conserva y avisa.
- **Checks requeridos:** además de bloquear ante cualquier check fallido o en curso, todo check que exija la rama destino debe estar en el commit de cabeza y haber pasado (`success`, `neutral` o `skipped`); se nombra cada uno que no, también con `--dry-run`, y ninguna opción lo salta.
    - **Dónde se leen,** ambos sin permisos de administración: `repos/{owner}/{repo}/branches/{branch}` (`protection.required_status_checks`, protección clásica; el endpoint `/protection` exige permisos de administración y no se usa) y `repos/{owner}/{repo}/rules/branches/{branch}` (rulesets activos del repositorio y de la organización).
    - **Ligados a una App:** un requisito ligado a una GitHub App lo cumple un check run de esa App con ese nombre, o un estado de commit publicado por su cuenta bot (`<slug>[bot]` en la lista de estados, contrastado con `apps/<slug>`). Un estado publicado por cualquier otro no cuenta, y no poder leer quién lo publicó es un error.
    - **Falla en cerrado:** un error, una respuesta sin los campos esperados o 100 reglas o más detienen el comando. La única excepción es el 403 "Upgrade to GitHub Pro or make this repository public to enable this feature" de la lectura de rulesets: ese plan no tiene reglas. Un servidor sin el endpoint de rulesets (404) es un error.
    - **Fuera de alcance:** las reglas que exigen otra cosa que un status check con nombre (workflows obligatorios, code scanning, despliegues). GitHub las aplica al mergear, salvo que la cuenta se salte el ruleset.
- **`--auto`** (2026-12-08, solo con tests): espera en la terminal y luego termina como siempre. Se eligió frente al auto-merge de GitHub, que solo espera lo que exige la protección de la rama, no crea el tag y no existe en repositorios privados del plan Free.
    - **Qué espera:** solo checks en ejecución, un check requerido que aún no está o un commit que todavía no tiene checks. Todo lo demás (un check fallido, falta de aprobación, cambios pedidos, un draft, conflictos, una regla del modelo incumplida) lo detiene en el acto.
    - **Qué mergea:** solo el commit que miró al principio. Un commit nuevo, otra base o una PR cerrada terminan la espera sin mergear nada. Todas las guardas se vuelven a leer cada vez, cada 20 segundos.
    - **Jobs tardíos:** después de esperar, los checks tienen que verse en verde dos veces antes del merge. Como sin `--auto`, un check no requerido que se registre después no se detecta.
    - **Límites:** `--timeout` (30 minutos por defecto) es tiempo de reloj; después no empieza ninguna espera nueva, aunque los checks que acaban de pasar conservan su lectura de confirmación. Una PR que otra persona mergee mientras tanto se informa como tal. Una lectura fallida de la API termina el comando; ejecútalo de nuevo. Cerrar la terminal o Ctrl-C no mergea nada. Con `--dry-run` no espera.

### `gh mate tag [--pr <número>]`

Crea el tag y la GitHub Release de una `release/*` o `hotfix/*` ya mergeada a la rama principal. `finish` lo
ejecuta automáticamente. También se puede correr a mano, por ejemplo si la PR se mergeó desde la web de GitHub.

1. **Valida** que la PR esté mergeada hacia la rama principal y que sea una `release/*` o `hotfix/*`. Sin `--pr`, usa la de la rama actual.
2. **Determina la versión:** en una `release/*`, la del nombre de la rama (`release/billing-1.5.0` → `1.5.0`). En un `hotfix/*`, el último tag `<servicio>/*` con el `patch` incrementado.
3. **Comprueba que sea la siguiente** al último tag `<servicio>/*` según la label `release-type/*`. Si no lo es (otra release entró antes), se detiene sin crear nada y lo explica.
4. **Crea el tag** `<servicio>/<versión>` por la API sobre el `merge_commit_sha` de la PR, nunca sobre la rama de la PR: con squash, los commits de la rama no están en la historia de `main`.
5. **Crea la GitHub Release** con la sección de esa versión del `CHANGELOG.md` como notas.
6. **Abre la PR de sincronización** `automated/sync-<servicio>-<versión>` de la rama principal a `develop`.

**Salida JSON (probada con tests):** `--json` deja stdout para un solo documento y manda el progreso a stderr: `schema` (`1`), `dry_run`, `pull_request` (`number`, `head`, `base`, `url`), `tag`, `tag_created`, `github_release` (`created`, `existed` o `null`), `sync_pr` (`number`, `url`, `merged`, o `null`), `pending` (lo que un dry run todavía haría: `tag`, `github_release`, `sync_pr`) y `warnings`. Una parada antes de escribir nada no imprime nada en stdout; una vez creado el tag o la release el documento se imprime aunque falle un paso posterior, y el código de salida y `warnings` dicen cómo terminar.

Es idempotente: si el tag ya existe sobre ese mismo commit, salta ese paso y sigue con los siguientes; si existe
sobre otro commit, se detiene con error. Después de esto, el deploy parte del tag y no forma parte de `gh mate`.

**Estado de la implementación de `tag` (2026-12-06, verificado en `github.com`):**
- **Hecho:** los pasos 1 a 6, idempotentes, para `release/*` y `hotfix/*`. El tag va sobre `merge_commit_sha`: con merge commit coincide con la punta de `main` (2 padres); con squash es el commit de squash (1 padre, la rama no es alcanzable). Sin `--pr` busca la PR **mergeada** de la rama actual.
- **Reglas que lo detienen sin crear nada:** la PR no está mergeada, se mergeó a otra rama que no es la principal, no es `release/*` ni `hotfix/*`, falla alguna regla de `check` (incluida `stale-version`), o el tag ya existe sobre **otro** commit (`gh mate` nunca mueve un tag).
- **Repetirlo:** un tag que ya está sobre ese commit se conserva; el resto de pasos se crean solo si faltan. Un hotfix que se repite encuentra su propio tag en vez de incrementar otra vez.
- **Hotfix:** con cero o un servicio en `.gh-mate` no hay nada que elegir. Con varios (2026-12-08), el servicio es el que nombra la label `service/<nombre>` de la PR; sin exactamente una de esas labels que nombre un servicio de la lista, se detiene (regla `service-label`).
- **PR de sincronización:** `automated/sync-<servicio>-<versión>` se crea en el commit de merge y la PR se abre lista para revisión, hacia `develop`.
- **Release notes:** salen del `CHANGELOG.md` (ver *Registro de cambios*). `finish` llama a `tag` automáticamente. Repetir `tag` después de mergear la PR de sincronización la informa y no crea nada, siempre que esa PR llevara el commit de la release; una cerrada sin mergear se abre de nuevo.

### `gh mate abort [--yes]`

Cierra la PR, borra la rama remota y la local, y vuelve a la rama base. Pide confirmación salvo que se pase
`--yes`, porque se perderían los commits locales no pusheados.

**Salida JSON (probada con tests):** `--json` deja stdout para un solo documento y manda el progreso, y la pregunta, a stderr (sin terminal sigue haciendo falta `--yes`): `schema` (`1`), `dry_run`, `branch`, `base`, `pull_request` (`number`, `url`, o `null`), `pr_closed`, `unpushed_commits`, `remote_branch_deleted`, `local_branch_deleted` y `warnings`. Una parada antes de cambiar nada no imprime nada en stdout; una vez cerrada la PR el documento se imprime aunque falle un paso posterior, y el código de salida y `warnings` dicen qué queda.

**Estado de la implementación (probado con tests):** solo actúa sobre la rama actual. Se niega si la PR ya está mergeada, si hay cambios sin commitear o si la rama de `origin` tiene commits que el clon no tiene, aunque se pase `--yes`. Antes de preguntar dice cuántos commits sin pushear se perderían. La rama remota se borra con `--force-with-lease`: si alguien pushea mientras tanto, se conserva. Si un paso remoto falla, se puede volver a ejecutar.

### `gh mate cleanup`

Borra las ramas locales cuya PR está mergeada o cerrada. Primero las lista y pide confirmación.

**Estado de la implementación (probado con tests):** solo borra una rama si su PR está mergeada o cerrada, no tiene otra abierta y todos sus commits están en esa PR; las demás se conservan y se dice por qué. Nunca borra la rama actual, `develop`, la principal ni ramas fuera del modelo. Confirma con `y/N` o `--yes`; la selección múltiple de la TUI no está implementada.

**Worktrees (probado con tests):** una rama que otra worktree tiene en checkout no se puede cambiar ni borrar. `start` y `abort` se rechazan antes de cambiar nada, indicando la rama y la worktree; `cleanup` conserva esa rama (`Kept <rama>: checked out in another worktree (<ruta>)`) y borra las demás sin fallar; `finish`, una vez hecho el merge, deja el clon donde está o conserva la rama local y dice qué worktree la tiene. `start` y `update` toman siempre la base de `origin/<base>`, nunca de una copia local atrasada.

### `gh mate check [--pr <número>]`

Valida una PR contra el modelo de §4: que el tipo de rama exista, que el destino corresponda a ese tipo, que
el nombre cumpla el patrón y el largo, que estén las labels obligatorias y, en una `release/*`, que la versión del nombre sea la
siguiente según el último tag `<servicio>/*` y la label `release-type/*`. Termina con código distinto de
cero y explica qué regla falla.

**Salida JSON (probada con tests):** `--json` imprime `schema` (`1`), `pull_request` (`number`, `head`, `base`), `ok` y `violations` (`[{rule, message}]`, vacía si `ok`). A diferencia de `status --json`, una regla incumplida es un *resultado*: el documento sale con `"ok": false` y el comando igual termina con código distinto de cero, así que el gate de CI no cambia. Solo una lectura fallida (API, `.gh-mate`, PR) deja stdout vacío, para que un stdout vacío nunca se lea como `ok`. El texto y los códigos de salida sin `--json` no cambian. El texto de afuera pasa por `Sanitize` antes de codificarse.

- **En CI:** lo ejecuta la GitHub Action de `gh-mate`, configurada como check obligatorio. Toma los parámetros de `.gh-mate` desde la rama destino.
- **En local:** sin `--pr`, valida la PR de la rama actual, así el developer ve el resultado antes que CI.
- **Reglas** (cada una con su nombre en la salida): `branch-name` (tipo y nombre válidos); `target` (la PR apunta al destino del tipo, con la rama principal tomada de `.gh-mate`); `label` (`release` lleva exactamente una `release-type/{major,minor,patch}`; `hotfix`, exactamente `release-type/patch`); `service-label` (con varios servicios, un `hotfix` lleva exactamente una label `service/<nombre>` que nombre uno de ellos); `release-name` (`release/<servicio>-<versión>` con un servicio de `.gh-mate`); `stale-version` (la versión es la siguiente al último tag `<servicio>/*` según la label). `changelog` (el `CHANGELOG.md` de un hotfix abierto no lo lista bajo una versión ya taggeada).
- **Supuesto, por confirmar:** sin la sección `[services]`, la rama de release es `release/<versión>` y los tags son `<versión>` sin prefijo. El diseño no lo definía.
- **Solo PRs abiertas:** sobre una PR ya mergeada o cerrada, `check` termina con un error claro. Antes la reevaluaba contra los tags actuales y fallaba con `stale-version` una vez creado el tag.
- **Tags:** `git/matching-refs` devuelve **todos** los tags en una sola respuesta e ignora `page` y `per_page` (medido con 130 tags en `github.com`), así que hay una sola petición, con un límite de 10 000 que da error y nunca trunca.
- **Sin tag previo,** `stale-version` no se puede comprobar y no falla: la primera versión es una decisión abierta.
- **Falla en cerrado:** si la API falla al leer la PR, `.gh-mate` o los tags, el comando termina con error y nunca con "todo bien". Los nombres de servicio de `.gh-mate` se validan, porque terminan en rutas de la API.
- **Modo CI:** con `GITHUB_ACTIONS=true`, `check` no necesita clon ni `gh mate init`. Toma el host de `GITHUB_SERVER_URL` (solo `https://<host>`), el repositorio de `GITHUB_REPOSITORY` y el token de `GH_TOKEN` o `GITHUB_TOKEN`; `--pr` es obligatorio. El token solo se envía al servidor del runner: se ignora la configuración de `gh` de la máquina (`api_host`, `http_unix_socket`). Si algo falta o es raro, falla antes de la primera petición. El token necesita `contents: read` y `pull-requests: read`. Cubierto por tests y probado en un runner de `github.com` (2026-12-07): una PR válida pasó y una `chore/*` hacia `main` falló con `[target]`. La Action (`action.yml`) compila el binario desde su propio código fijado y no necesita checkout; el workflow `security gate` ejecuta `scripts/check.sh` en cada PR y en `main`.

### Registro de cambios (`CHANGELOG.md`)

Registra qué ramas llegan a producción en cada versión.

- **Un solo archivo:** en la raíz del repositorio, también en un monorepo, sea cual sea la carpeta del clon donde se ejecute el comando.
- **Quién lo escribe:** `gh mate start release` y `gh mate start hotfix` lo actualizan en su rama con un commit, así pasa por la revisión de la PR como cualquier otro cambio.
- **De dónde sale:** en una release, de las PRs mergeadas a `develop` desde el último tag del servicio, consultadas por la API; en un hotfix, de su propia PR. De cada PR solo se usa el nombre de su rama (`head.ref`).
- **Formato:** una sección por versión (`## billing 1.5.0 - 2026-12-06`), con una línea por PR agrupada por tipo: `feature/crear-sistema-login (#123)`.
- **Release notes:** `gh mate tag` usa la sección de esa versión como notas de la GitHub Release.
- **Implementado (2026-12-06, verificado en `github.com`):** el contenido de una release es lo que está en la rama de release y **no** en el último tag (`git rev-list <tag>..<rama>`, sin el commit `chore: start` de la propia herramienta). Cada commit se resuelve a su PR por la API (`commits/{sha}/pulls`); se descartan las PRs `automated/*` y las que no se mergearon a `develop`. No se usan fechas, que dejarían fuera las PRs mergeadas mientras la release se estabilizaba. Si un commit no tiene PR (un push directo), se avisa por stderr con el número, no se oculta. Más de 500 commits es un error, nunca una lista parcial.
- **Formato real:** `## <servicio> <versión> - <fecha UTC>`, y debajo `### Features`, `### Fixes` y `### Other` según el tipo de la rama; una línea por PR, `feature/alpha (#13)`, reducida a una sola línea de hasta 150 caracteres.
- **Seguridad:** si `CHANGELOG.md` es un enlace simbólico, `start` se niega a escribir (un clon hostil podría apuntarlo a otro archivo). El nombre de una rama no puede inyectar encabezados ni secuencias de escape.
- **Idempotente:** si la sección de esa versión ya existe, no se reescribe. Un tag local con el mismo nombre que apunte a otro commit que el de `origin` hace fallar el comando con una explicación; `gh mate` nunca mueve un tag.
- **Release notes:** `gh mate tag` usa el cuerpo de esa sección. Si falta el archivo o la sección, usa `Release <tag>` y avisa; si el archivo no se puede leer, falla y no publica.
- **Monorepo (2026-12-08, probado con tests, todavía no en `github.com`):** una release de un servicio con `path` lista las PRs que tocan su carpeta, más las que no tocan ninguna carpeta declarada; un servicio sin ella recibe todas las PRs. Los archivos de cada PR se leen de `pulls/{n}/files`, de 100 en 100, contando los dos nombres de un renombrado. Una página que falla es un error, y también lo son 3000 archivos, donde GitHub corta sin avisar: no se escribe nada. Una sección escrita y commiteada a mano se conserva.
- **Hotfix (2026-12-08):** `.gh-mate` debe listar los mismos servicios en la rama principal y en `develop` (dos listas de varios servicios pueden diferir, por ejemplo un servicio añadido en `develop` y aún sin publicar, siempre que la rama principal liste el servicio del hotfix), y un `CHANGELOG.md` sin versionar lo detiene antes de escribir nada. cuando su PR ya existe, la sección de la siguiente versión patch lista esa PR. Los tags se leen antes de escribir nada; si todavía no hay tag no hay sección, y lo dice. Si la versión ya tiene una sección que no lista la PR, se deja como está y `start` lo avisa.
- **Un hotfix adelantado (2026-12-08, solo con tests):** si antes se taggea otro release o hotfix del servicio, `check` y `finish` rechazan la PR (regla `changelog`) mientras su sección siga bajo esa versión, y repetir el mismo `start` pasa la PR a una sección del siguiente patch. No se detecta una sección editada a mano sin la línea de la PR. Si la versión siguiente ya tiene la sección de otro hotfix, no se mueve nada y `start` pide hacerlo a mano. Una sección nueva va debajo de la introducción del archivo. Al mover, solo se quita la línea de la PR de la sección vieja; la sección se va entera cuando solo quedan encabezados, y el texto añadido a mano se queda bajo su versión.
- **Verificado en `github.com` (2026-12-06):** la PR conserva `head.ref` después del merge con squash y de borrar la rama. Por verificar todavía en GHE.

### Modo interactivo (TUI)

**Regla:** las pantallas interactivas aparecen solo cuando stdin y stdout son una terminal y faltan
argumentos obligatorios. Con todos los argumentos, con `--no-interactive` o fuera de una terminal, cada
comando corre sin preguntar nada, así se puede usar en scripts.

| Caso | Interacción |
|---|---|
| `gh mate start` sin argumentos | Formulario `huh` en tres pasos: el tipo; el nombre, validado mientras se escribe y mostrando la rama resultante en vivo; y, para una release, el servicio y el incremento con la versión calculada. Un hotfix en un monorepo pregunta el servicio antes del nombre |
| `gh mate cleanup` | Selección múltiple de las ramas mergeadas o cerradas, todas preseleccionadas |
| Confirmación de `abort` / `cleanup` | Confirmación `huh` |

**Estado de la implementación del formulario de `start` (2026-12-08):**
- **Cuándo:** también cuando falta solo una parte (`start feature`, `start release billing`); se preguntan solo los pasos que faltan. El tipo también ofrece `support`, que pregunta el servicio (en un monorepo) y la línea, y muestra la rama y el tag del que saldría. Una release también ofrece `auto`, al final para que nunca sea la opción por defecto; la versión la decide `start` al enviar.
- **Vista previa:** la rama sigue cada tecla del nombre; en una release, la versión y la rama siguen la opción resaltada. Un nombre que el modelo rechaza se explica y no se puede enviar. Si la versión no se puede calcular (todavía no hay tag), se muestra el motivo y al enviar falla con el error habitual. Los tags se leen en segundo plano y una tecla los espera como máximo 150 ms («still reading the tags»), así que una API lenta retrasa Esc una fracción de segundo como mucho; el resultado aparece en una tecla posterior y el campo de nombre no deja enviar hasta que se lean.
- **Cancelar:** Esc o Ctrl-C termina con `start cancelled: nothing was changed` y salida distinta de cero.
- **`--branch-only`:** no se ofrecen `release` ni `support`.
- **`--no-interactive`:** por ahora solo `start` tiene la opción.
- **Librería:** `charm.land/huh/v2` (la ruta v2 de `charmbracelet/huh`). No se usa su modo accesible: descarta los errores de los campos, no se puede cancelar y acepta una respuesta inválida cuando se acaba la entrada. Los formularios se prueban con entrada de teclas simulada.

## 6. Errores e idempotencia

| Falla | Comportamiento |
|---|---|
| Falla el push (red, permisos) | La rama local queda. Volver a correr `start` retoma desde el push. |
| Falla la creación de la PR | La rama queda pusheada. Volver a correr `start` crea solo la PR. |
| La rama existe con otra base | Se detiene y muestra la diferencia. Nunca la resetea. |
| Árbol de trabajo con cambios | Se detiene antes de cambiar de rama. Nunca hace stash automático. |
| Tipo de rama desconocido en `status`/`finish` | Explica la forma esperada `<tipo>/<nombre>` |
| Falla `gh mate tag` después del merge | El merge ya está hecho y no se revierte. `finish` lo informa y `gh mate tag` se repite sin duplicar nada. `status` avisa mientras falte el tag. |

## 7. Seguridad

- **Credenciales:** no guarda ninguna. Todo pasa por la autenticación de `gh` y el remoto configurado en git.
- **Hosts de confianza:** las credenciales solo se envían a `github.com`, a los `<nombre>.ghe.com` y a los hosts que `gh` ya conoce (`hosts.yml` o `GH_HOST`). El host sale del `origin`, que un repositorio ajeno controla, y `go-gh` entrega `GH_ENTERPRISE_TOKEN` para cualquier host que no sea `github.com`. La comparación es exacta: `*.github.com` no se trata como `github.com`.
- **Todo lo que viene de fuera es hostil:** el host, el dueño y el nombre del repositorio (del `origin`) y el login (de la API) se validan con patrones estrictos antes de llegar a `git` o a la terminal. Así un valor que empieza con `-` no se lee como una opción (`git config` lo hace), y no se pueden imprimir secuencias de escape. Además, `git config` se invoca con `--`.
- **Tiempos de espera:** las peticiones a la API tienen un límite de 15 segundos.
- **Puerta de seguridad:** `scripts/check.sh` corre antes de cada commit y push (hooks de `.githooks/`, que se activan con `scripts/install-hooks.sh`): `gofmt`, `go vet`, `staticcheck`, `gosec`, `govulncheck`, `go mod verify`, una búsqueda de secretos (sobre lo staged y sobre el árbol de trabajo, con autotest, y que falla en cerrado si el escaneo mismo falla), herramientas con versión fijada y tests con el detector de carreras. `--no-verify` la salta, así que CI debe ejecutarla también.
- **Cuenta equivocada:** el registro por clon (`gh mate init`) y su verificación en cada ejecución evitan crear ramas, PRs o tags con una cuenta que no corresponde. Lo único que guarda es el nombre de la cuenta, en `.git/config`.
- **Force push:** solo `--force-with-lease`, solo sobre la rama propia del usuario, nunca sobre `develop` ni `main`.
- **Validación de entrada:** el nombre del usuario pasa por el regex antes de llegar a `git` o a la API. Los procesos se lanzan con listas de argumentos (`exec.Command`), nunca a través de un shell.
- **Comandos destructivos:** `abort` y `cleanup` piden confirmación. Toda pregunta `y/N` descarta antes lo tecleado antes de que apareciera, para que una pulsación doble en una pantalla anterior no pueda contestarla. `cleanup --json` imprime `schema` (`1`), `dry_run`, `branches` (`branch`, `pull_request`, `state`, `deleted`), `kept` (`branch`, `reason`) y `warnings`; el progreso y la pregunta van a stderr, no se imprime nada en stdout si se detiene antes de borrar, y el documento se imprime aunque falle un borrado.

## 8. Pruebas

- **Runner:** `go test`.
- **Tests unitarios:**
    - validación de nombres;
    - la tabla del modelo: cada combinación de tipo y destino, válida e inválida;
    - lectura de los parámetros de `.gh-mate`, con y sin el archivo;
    - cálculo de la siguiente versión a partir de los tags.
- **Tests de integración:**
    - cada test crea un repositorio bare como `origin` en `t.TempDir()` y usa el `git` real;
    - la API de GitHub es un servidor `httptest`, así no hace falta red ni GHE;
    - `go-gh` apunta a ese servidor mediante un cliente HTTP inyectado.
- **Tests de la TUI:** los formularios `huh` se prueban a través de su modo accesible o con entrada simulada. El comportamiento no interactivo lo cubren los tests de integración. El `dashboard` se prueba enviando mensajes a su modelo y, una vez, entrada simulada al programa real; no se usa `teatest`, para no sumar otra dependencia.
- **Casos:**
    - `start` para cada tipo;
    - reintento después de un push fallido y después de una creación de PR fallida;
    - nombres inválidos y demasiado largos;
    - `check` sobre una `release/*` cuya versión quedó desactualizada;
    - `tag` después de un merge con squash y de uno con merge: el tag apunta a `merge_commit_sha`;
    - `tag` repetido (mismo commit) y con un tag existente sobre otro commit;
    - `tag` con una versión que ya no es la siguiente;
    - generación del `CHANGELOG.md` con las ramas de cada PR;
    - árbol de trabajo con cambios;
    - `update` con conflicto;
    - `finish` con checks fallidos;
    - confirmación en `abort` y `cleanup`;
    - `--no-interactive` con argumentos faltantes.
- **Matriz de CI:** Windows, Linux y macOS.
- **Prueba manual:** un repositorio sandbox en GHE antes de distribuir la herramienta.

## 9. Capacidades candidatas (no comprometidas)

**Ninguna de estas ideas forma parte del alcance.** La prioridad es lo que necesitamos para mantener el modelo de Gitflow. Cada idea
de esta lista entra solo si sirve a ese objetivo.

| Capacidad | Posible uso en `gh mate` |
|---|---|
| Dashboard (**construido**: `gh mate dashboard`, §5) | Pantalla `bubbletea` con las ramas y PRs del usuario, su estado, checks y revisión; con teclas ejecuta `ready`, `update`, `finish` y `abort` |
| Simulación (**construida**: `--dry-run`) | Mostrar qué harían `start`, `finish`, `abort`, `cleanup`, `ready`, `update` y `tag`, sin pushear, mergear ni borrar nada. Las comprobaciones previas de la ejecución real, sin preguntas y con un cliente de API de solo lectura; puede hacer `git fetch`. El changelog no se genera; en un hotfix dice qué versión agregaría |
| Salida JSON (**iniciada**: `status --json`, `check --json`, `ready --json`, `finish --json`, `abort --json`, `update --json`, `tag --json`, `start --json`, `cleanup --json`, `commands --json`) | Scripts, CI y agentes. `init`, `dashboard` y `commit-msg` no la tienen a propósito: una configuración que se hace una vez, una pantalla interactiva y un hook de git |
| Crear la PR lista para revisión | No usar el draft cuando haga falta |
| Nombre exacto de la rama | Reemplazar el nombre generado, que igual se valida contra el patrón del §4 |
| Texto de la PR | Reemplazar el título y el cuerpo generados |
| Metadatos extra de la PR | Se suman a la `label` del tipo |
| Comportamiento ante una rama existente | Hacer explícito y opcional el comportamiento de `start` que la retoma |
| Saltar el fetch | Trabajar sin red o con un fetch reciente |
| Worktrees | Abrir un hotfix sin salir de la feature actual (mejora futura) |
| Referencia a una tarea | Fuera de alcance: el nombre lo escribe el usuario y `gh mate` no se conecta a gestores de tareas |

**Descartado:**
- **El modelo atado a issues.** `gh mate` trabaja a partir del tipo de rama.
- **Deducir el tipo por labels**. En `gh mate` el tipo es siempre explícito.
- **La configuración global del usuario.** Los parámetros son de cada repositorio, así que se quedan en `.gh-mate`.
- **El soporte de forks.** El flujo previsto no lo necesita.
- **Cerrar issues al mergear.** No forma parte de Gitflow.

## 10. Preguntas abiertas

- [ ] **Bloqueante:** ¿el plan de GHE de la organización tiene PRs en draft? Sin esto R1 no se cumple. Confirmarlo antes de implementar.
- [ ] **Bloqueante:** ¿la versión de GHE soporta workflows obligatorios a nivel de organización (§4, Seguridad)? Si no, el check depende de `CODEOWNERS` sobre `.github/workflows/`.
- [x] ~~¿El nombre de la rama de release lleva la versión y CI la toma de ahí?~~ Resuelto como propuesta: el nombre lleva la versión, CI la calcula de la label y del último tag, y `check` falla si no coinciden (§5, `start`).
- [x] ~~¿El título de la PR sigue Conventional Commits?~~ Resuelto: es el nombre que escribe el usuario; solo con `commits.convention` recibe el prefijo del tipo de rama (§4).
- [x] ~~¿La clave de Jira es obligatoria?~~ Resuelto: no. El nombre es libre.
- [ ] ¿Qué matices del modelo hay que soportar, y cuáles se resuelven como parámetros de `.gh-mate`?
- [ ] ¿`chore/` es el único tipo adicional necesario, o hace falta también `docs/`? Hoy `docs/` no está en la tabla del §4.
- [x] ~~¿Las operaciones sobre la PR van por la API o por el ejecutable `gh`?~~ Resuelto: por la API con `go-gh` (§3).
- [ ] ¿Cuál es la primera versión de un servicio sin tags?
- [x] ~~En un monorepo, ¿el `CHANGELOG.md` es uno por servicio o uno solo?~~ Resuelto: uno solo en la raíz; las PRs se atribuyen por las carpetas declaradas en `.gh-mate` (§5, *Registro de cambios*).
- [x] ~~En un monorepo, ¿cómo sabe `gh mate tag` el servicio de un `hotfix/*`, cuyo nombre no lo lleva?~~ Resuelto: por la label `service/<nombre>` de la PR, que pone `start`.
- [x] ~~¿Cómo entra un `hotfix/*` al `CHANGELOG.md`, si no hay rama de release donde commitearlo?~~ Resuelto: `start hotfix` commitea su sección en la rama del hotfix cuando la PR ya existe.
- [ ] ¿Los rulesets de GHE permiten a los developers crear tags `<servicio>/*`? Si los restringen, `gh mate tag` falla con permisos.
- [ ] ¿`gh mate check` en CI debe verificar algo equivalente al registro, por ejemplo que el actor de la Action sea el esperado? Hoy queda exento.
- [ ] ¿`init` debe poder registrar varios repositorios a la vez (por ejemplo todos los clones de un directorio)? Hoy es uno por clon.

## 11. Orden de implementación

1. **`check`, `start` y `tag`.** Dan casi todo el valor (R1, R2, R3, R8) y validan la arquitectura de punta a punta.
2. **`status`, `update`, `ready`, `finish`, `abort`, `cleanup`** (R4).
3. **Capacidades candidatas del §9**, solo si siguen sirviendo al modelo (el `dashboard` ya está construido).

## 12. Hallazgos de la verificación de punta a punta (2026-12-09)

- **Hotfix y releases en paralelo:** dos PR en curso escriben su sección de `CHANGELOG.md` en el mismo lugar, así que el segundo en llegar entraba en conflicto. `gh mate update` ahora lo resuelve cuando `CHANGELOG.md` es el único archivo en conflicto y el PR es un release o hotfix cuya sección puede volver a escribir (mismo nombre de rama, misma etiqueta): toma la copia del destino, escribe de nuevo la sección de este PR (un hotfix recibe el siguiente parche, como en `start`), fusiona y hace push. La fusión se publica antes de escribir la sección, porque un release lista sus PR preguntando a GitHub por cada commit. `update` ignora la configuración de `rerere` del usuario, así que un conflicto que git resolvería con una resolución grabada se reconoce igual. Cualquier otro conflicto, o uno del que no esté seguro, se detiene como antes y deja la fusión en curso para una persona.
- **`status`** avisa cuando el PR va a una rama distinta de la que exige su tipo, como ya hacen `check` y `finish`.
- **`init --conventional`** lo dice cuando `.gh-mate` ya exige Conventional Commits.
- **`--dry-run`** también en `ready`, `update` y `tag`: cada uno dice sus pasos y no escribe nada.
- **`gh mate commands [acción]`** lista cada acción con su uso y cada flag (tipo, valor por defecto, significado). Se lee del árbol de comandos, así que no puede diferir de `--help`, y no necesita cuenta registrada. Con `--json`: `schema` (`1`) y `actions` (`name`, `usage`, `description`, `flags` con `name`, `type`, `default`, `description`).
