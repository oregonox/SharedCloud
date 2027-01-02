# MesDrives

<img src="app/images/icon.svg" alt="icône de l'appli" width="72" />

Appli personnelle pour Android et Windows, en français, qui affiche et gère les fichiers de l'appareil, de Google Drive, de kDrive et de Filen, avec des dossiers chiffrés sur Google Drive et kDrive.

**Basé sur [RSAF](https://github.com/chenxiaolong/RSAF)** d'Andrew Gunnerson (version 4.24), qui utilise [rclone](https://rclone.org/). Ce projet n'est affilié ni à RSAF, ni à rclone, ni à Google, Infomaniak ou Filen.

* Télécharger l'APK : [dernière version](https://github.com/oregonox/SharedCloud/releases/latest)
* Mode d'emploi, clé de signature et identifiant Google : [guide](docs/GUIDE.md)
* Appli Windows, à créer soi-même en un double-clic : [guide Windows](docs/WINDOWS.md)

Ce qui change par rapport à RSAF :

* interface en français et assistants de connexion ;
* dossiers chiffrés créés avec le type `crypt` de rclone et ses options par défaut, donc lisibles avec rclone sur PC ;
* verrouillage activé par défaut, et fichiers inaccessibles quand l'appli est verrouillée ;
* jetons et mots de passe jamais écrits dans les journaux ;
* certificats ajoutés à la main sur le téléphone refusés, contre l'interception des connexions ;
* le même affichage sur Android et Windows, avec un code commun dans [`rcbridge/core/`](rcbridge/core) ;
* explorateur de fichiers intégré : téléphone, clouds et dossiers chiffrés, avec copie et déplacement de l'un à l'autre ;
* dossiers communs gardés à l'identique dans les clouds de votre choix, chiffrés par l'appli sur Google Drive et kDrive ;
* page des photos et vidéos de l'appareil photo et des clouds, avec les autres dossiers de l'appareil à côté, par jour, semaine, mois, année ou dossier, avec un filtre « pas sauvegardées », et affichage de chaque dossier en grandes vignettes ;
* lecture des vidéos dans l'appli, y compris celles des clouds et des dossiers chiffrés, sans copie déchiffrée sur l'appareil ;
* recadrer, tourner ou inverser une photo, en gardant l'original ;
* souvenirs : les photos prises le même jour, les années passées ;
* vérification des mots de passe notés pour les dossiers chiffrés ;
* albums, et date de prise de vue lue dans les photos ;
* libérer de la place : les photos sont supprimées du téléphone après vérification de leur copie dans un cloud ;
* gros fichiers et doublons, dans tous les clouds ;
* corbeille de 30 jours pour les fichiers du téléphone ;
* sauvegarde automatique des nouvelles photos vers un cloud ou un dossier chiffré ;
* importation de Google Photos à partir des fichiers de Google Takeout, avec les dates, les albums et sans doublons ;
* miniatures chiffrées gardées sur l'appareil, pour afficher tout de suite les photos des clouds ;
* fichiers et dossiers gardés hors connexion, dans des copies chiffrées sur l'appareil ;
* enregistrement de ce que les autres applis partagent, directement dans un dossier, même chiffré (téléphone) ;
* scanner de documents : photo, redressement automatique, PDF de plusieurs pages enregistré directement dans un dossier, même chiffré (téléphone) ;
* PDF : lecture, pages à tourner, déplacer, supprimer ou réunir, texte, coches, surligneur, dessin, signature, images, mot de passe et réduction de la taille (téléphone) ;
* favoris, pour retrouver ensemble des fichiers et dossiers de tous les clouds ;
* albums et favoris identiques sur tous les appareils, gardés chiffrés dans un dossier commun ;
* liens de partage pour les fichiers de Google Drive et kDrive, avec la liste des liens créés et un bouton pour les arrêter ;
* recherche par nom, partout ou dans le dossier ouvert, et, pour les dossiers choisis, dans le texte des documents (PDF, Word, Excel, PowerPoint, LibreOffice, texte) ;
* tri par nom, date de modification ou de création, taille ou type ;
* accès aux fichiers du téléphone facultatif : tout, seulement certains dossiers, ou rien ;
* sauvegarde Android désactivée ;
* ni pub, ni télémétrie, ni serveur intermédiaire.

Licence : [GPL-3.0](LICENSE), comme RSAF. Les mentions d'auteur d'origine sont conservées.

La suite est la documentation d'origine de RSAF. Ses liens de téléchargement et son empreinte de signature concernent RSAF, pas MesDrives.

---

# RSAF

RSAF is an Android document provider for the wonderful [rclone](https://rclone.org/). It allows any app that supports Android's Storage Access Framework (SAF) to access remote files via rclone's backends.

RSAF is not itself a file manager, but any file manager supporting SAF, including the one built into Android (Settings -> Storage -> Documents), can make use of it.

<img src="metadata/en-US/images/phoneScreenshots/light.png" alt="light mode screenshot" width="200" /> <img src="metadata/en-US/images/phoneScreenshots/dark.png" alt="dark mode screenshot" width="200" />

## Features

* Supports Android 9 and newer
* Supports all rclone remote backends, including those that require OAuth 2.0
* Supports importing and exporting the rclone configuration file
* Supports random reads
* Supports server-side copy/move for rclone backends implementing this feature
* Supports client applications that request access to a file descriptor
* Supports client applications that open entire directories with `ACTION_OPEN_DOCUMENT_TREE`
* Supports pretending to be local storage for apps that block remote SAF roots
* [No required permissions besides network access](#permissions)

## Limitations

* The configuration interface is not translated.

    * In order to keep RSAF's code as simple as possible, the configuration system presents interactive questions just like the `rclone config` command. Due to this, the questions are always shown in English as rclone currently does not have internationalization support.

* Although RSAF allows random writes, rclone does not support it efficiently and will download and reupload the whole file.

    * This is the same behavior as with `rclone mount --vfs-cache-mode writes`.

* Fancier file descriptor system calls are not supported.

    * Due to [Android API limitations](https://developer.android.com/reference/android/os/ProxyFileDescriptorCallback), only the normal `lseek()`/`read()`/`pread()`/`write()`/`pwrite()`/`fsync()` system calls are supported. Notably, `ftruncate()` is not supported.

    * Also, due to Android's internal implementation details with regards to FUSE, `close()` is asynchronous (and cannot be made synchronous). Files may not be fully uploaded yet when `close()` returns. This breaks some common scenarios, like writing to a temporary file and then renaming it afterwards. This is impossible to handle in a foolproof way, but RSAF will try to work around the problem by making file renaming, copying, and moving wait until the relevant background uploads are complete.

* Client applications may not be able to detect when errors occur.

    * Android's document provider API doesn't provide a way to properly report errors for certain operations, like listing a directory. Some apps may treat an error (`null` response) and an empty directory as the same.

* RSAF will crash if it is backed up and restored by root-based backup tools.

    * In order to keep credentials secure, the internal config file is encrypted with a password that's wrapped by a hardware key. Even with root access, it is impossible to back up hardware keys. Thus, when restoring RSAF's app data using these root-based backup tools, RSAF will not be able to decrypt its config file. Instead, use the builtin config import/export feature.

    * RSAF can optionally use Android's built-in backup feature: Google Drive on official Android builds or Seedvault on some custom Android OS's. If the `Allow Android backups` option is enabled, then Android will be able to back up RSAF's app data in these two scenarios:

        1. The backup mechanism is end-to-end encrypted
        2. The app data is being directly sent to a new device as part of the device setup, without it first being uploaded to the cloud

      This option is disabled by default because there's no way for RSAF to verify that these conditions are actually true. For example, some older OEM Android builds have backup systems that lie about end-to-end encryption. It is important for the backup mechanism itself to be secure because RSAF backs up its rclone configuration in plain-text.

## File operation semantics

When creating, renaming, copying, or moving a file/directory, RSAF will add a counter to the filename to try and avoid conflicts (eg. `file(1).txt`) if the target path already exists. This matches the Storage Access Framework's behavior for local files, though RSAF extends this to copying/moving instead of just file creation/renaming. However, this feature cannot be implemented in a completely foolproof way. If two client applications try to create files with the same name at the same time, they still might end up clobbering each other's data, even with the added counter.

## Usage

1. Download the latest version from the [releases page](https://github.com/chenxiaolong/RSAF/releases). To verify the digital signature, see the [verifying digital signatures](#verifying-digital-signatures) section.

2. Import an existing rclone configuration or configure one from scratch within RSAF.

3. That's it! The configured remotes are now available via the Storage Access Framework.

## Permissions

The main permission RSAF requires is the `INTERNET` permission. It is used only to allow rclone to access the configured remotes. RSAF does not and will never have ads or telemetry.

On Android 17+, the `ACCESS_LOCAL_NETWORK` permission is needed to access hosts on the local network. It is not required for accessing other hosts on the internet.

The `RECEIVE_BOOT_COMPLETED` permission is used to automatically resume pending uploads if they were interrupted due to a crash or reboot.

Allowing notifications and disabling battery optimizations are optional, but strongly recommended. These are needed to allow RSAF to reliably run in the background after a client app closes a file, which is when file uploads actually begin.

On Android 11+, RSAF can optionally request the `MANAGE_EXTERNAL_STORAGE` (All files) permission. This allows rclone to access files in `/sdcard`, which may be useful for wrapper remotes. For example, this allows using a `crypt` remote to transparently encrypt and decrypt files in a local directory.

## Verifying digital signatures

First, use `apksigner` to print the digests of the APK signing certificate:

```
apksigner verify --print-certs RSAF-<version>-<arch>-release.apk
```

Then, check that the SHA-256 digest of the APK signing certificate is:

```
b2506499bea1c5a6e658f07be6773fe486999dc124204c6522af7407503ac9f9
```

Alternatively, if `apksigner` is not installed, the APK files can be verified against the external `.apk.sig` SSH signatures using [the steps here](https://github.com/chenxiaolong/chenxiaolong/blob/master/VERIFY_SSH_SIGNATURES.md).

## Building from source

Before building, the following tools must be installed:

* Android SDK
* Android NDK
* `go` (golang compiler)

Once the dependencies are installed, RSAF can be built like most other Android apps using Android Studio or the gradle command line.

To build the APK:

```bash
./gradlew assembleDebug
```

The APK will be signed with the default autogenerated debug key.

To create a release build with a specific signing key, set the following environment variables:

```bash
export RELEASE_KEYSTORE=/path/to/keystore.jks
export RELEASE_KEY_ALIAS=alias_name

read -r -s RELEASE_KEYSTORE_PASSPHRASE
read -r -s RELEASE_KEY_PASSPHRASE
export RELEASE_KEYSTORE_PASSPHRASE
export RELEASE_KEY_PASSPHRASE
```

and then build the release APK:

```bash
./gradlew assembleRelease
```

**NOTE**: For reproducible builds on Windows, the `core.autocrlf=false` and `core.eol=lf` global git config options must be set before cloning the repo. No workarounds are needed on other platforms.

### Android Studio

When loading the project in Android Studio, it might be necessary to build rcbridge once first:

```bash
./gradlew rcbridge
```

Even though AGP (Android Gradle Plugin) is set up so that `rcbridge` is a `preBuild` dependency of all Android-related components, Android Studio seems to have trouble syncing the gradle project if rcbridge's `.aar` file doesn't exist yet. There is no issue when building on the command line.

## Dedication

RSAF is dedicated to my cat Meow-Meow, who unexpectedly passed away during the initial development of the project.

<img src="app/images/meow-meow.jpg" alt="app icon" width="512" />

## Contributing

([AI policy](https://github.com/chenxiaolong/chenxiaolong/blob/master/AI_POLICY.md))

Bug fix and translation pull requests are welcome and much appreciated!

If you are interested in implementing a new feature and would like to see it included in RSAF, please open an issue to discuss it first. This is a side project that I work on for fun, so I'm hesitant to add features I won't personally use. I intend for RSAF to be as simple and low-maintenance as possible.

## License

RSAF itself is licensed under GPL-3.0-only. Please see [`LICENSE`](./LICENSE) for the full license text.

The bundled rclone is [licensed under MIT](https://rclone.org/licence/).
