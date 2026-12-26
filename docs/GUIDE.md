# Guide de MesDrives

- [Clé de signature](#signature) : à faire une seule fois, avant le premier APK
- [Installer l'appli](#installer)
- [Identifiant client Google](#google) : facultatif mais recommandé
- [Voir et gérer vos fichiers](#fichiers)
- [Premiers essais](#essais)
- [Lire le dossier chiffré sur un PC](#pc)

> Ne collez jamais un mot de passe, un jeton ou une clé dans une discussion, un ticket ou un fichier du dépôt : ce dépôt est public.

<a name="signature"></a>

## Clé de signature

Android n'accepte une mise à jour que si elle est signée avec la même clé que la version installée. Cette clé doit rester secrète, et **si vous la perdez, vous ne pourrez plus mettre à jour l'appli** : il faudra la désinstaller et la configurer à nouveau.

### 1. Installer Java sur votre PC

Téléchargez et installez la version « LTS » depuis <https://adoptium.net>, puis ouvrez un **nouveau** terminal (sous Windows : PowerShell).

### 2. Créer la clé

Sous Windows (PowerShell), placez-vous d'abord dans vos documents :

```powershell
cd ([Environment]::GetFolderPath("MyDocuments"))
```

Créez ensuite la clé. La commande est la même sous Windows, macOS et Linux :

```bash
keytool -genkeypair -keystore mesdrives.p12 -storetype PKCS12 -alias mesdrives -keyalg RSA -keysize 4096 -validity 20000 -dname "CN=MesDrives"
```

`keytool` demande deux fois un mot de passe. Choisissez-en un long (20 caractères ou plus), sans accent, dans votre gestionnaire de mots de passe. Rien ne s'affiche pendant la saisie, c'est normal.

Ne changez pas `CN=MesDrives` : ce texte est visible dans l'APK publié, donc n'y mettez pas votre nom.

### 3. Sauvegarder la clé

Copiez le fichier `mesdrives.p12` à deux endroits sûrs (par exemple une clé USB et votre gestionnaire de mots de passe), et gardez son mot de passe. Ne mettez jamais ce fichier dans le dépôt.

### 4. Copier la clé dans le presse-papiers

Sous Windows (PowerShell) :

```powershell
[Convert]::ToBase64String([IO.File]::ReadAllBytes("$PWD\mesdrives.p12")) | Set-Clipboard
```

Sous macOS :

```bash
base64 -i mesdrives.p12 | pbcopy
```

Sous Linux, affichez le texte puis copiez-le :

```bash
base64 -w0 mesdrives.p12
```

### 5. Donner la clé à GitHub

Ouvrez <https://github.com/oregonox/SharedCloud/settings/secrets/actions> et créez deux secrets avec **New repository secret** :

| Name | Secret |
| --- | --- |
| `RELEASE_KEYSTORE_BASE64` | collez le contenu du presse-papiers |
| `RELEASE_KEYSTORE_PASSPHRASE` | le mot de passe choisi à l'étape 2 |

Ces secrets sont chiffrés : personne ne peut les relire, même dans un dépôt public. Copiez ensuite un autre texte pour vider le presse-papiers.

### 6. Lancer la compilation

L'APK est compilé à chaque commit sur `main`. Pour le lancer à la main : onglet **Actions**, workflow **APK**, bouton **Run workflow**.

<a name="installer"></a>

## Installer l'appli

1. Sur le téléphone, ouvrez <https://github.com/oregonox/SharedCloud/releases/latest>.
2. Téléchargez le fichier `.apk` et ouvrez-le.
3. Autorisez votre navigateur à installer des applis si Android le demande.

L'appli demande un verrouillage d'écran (code, schéma ou mot de passe). Une nouvelle version s'installe par-dessus l'ancienne, sans perdre la configuration.

<a name="google"></a>

## Identifiant client Google

Sans identifiant personnel, l'appli utilise celui de rclone. Il est partagé entre tous ses utilisateurs, donc lent, et Google et rclone sont en train de le retirer. En créer un est gratuit. Les noms exacts des boutons peuvent changer.

1. Ouvrez <https://console.cloud.google.com> et créez un projet, par exemple `MesDrives`.
2. Cherchez **Google Drive API** et activez-la.
3. Ouvrez **Google Auth Platform** (ou « Écran de consentement OAuth ») et cliquez sur **Commencer**. Indiquez un nom et votre e-mail, puis choisissez l'audience **Externe**.
4. Dans **Accès aux données**, ajoutez l'autorisation `https://www.googleapis.com/auth/drive`.
5. Dans **Audience**, cliquez sur **Publier l'application**. Si l'appli reste en mode « Test », Google coupe la connexion au bout d'une semaine. La validation par Google n'est pas nécessaire pour votre usage personnel. Si le bouton est grisé, Google demande d'abord une page d'accueil et une page de confidentialité dans **Branding** : une page web gratuite, par exemple sur GitHub Pages, suffit.
6. Dans **Clients**, créez un client OAuth de type **Application de bureau**.
7. Copiez l'**identifiant client** et le **code secret** dans l'assistant Google Drive de l'appli.

À la connexion, Google affiche « Google n'a pas validé cette application ». C'est normal, car c'est la vôtre : choisissez **Paramètres avancés**, puis continuez.

<a name="fichiers"></a>

## Voir et gérer vos fichiers

L'appli s'ouvre sur vos fichiers : le téléphone, puis vos clouds et vos dossiers chiffrés. La roue dentée ouvre les **Paramètres** : connexions, sécurité et options.

### Choisir ce que l'appli voit du téléphone

Au départ, elle ne voit rien. Touchez **Accès aux fichiers du téléphone**, puis choisissez :

- **Autoriser tout le téléphone** : Android ouvre une page où vous activez l'accès. L'appli voit alors tous vos fichiers, sauf les données privées des autres applis.
- **Choisir un dossier** : l'appli ne voit que ce dossier. Vous pouvez en ajouter plusieurs. Android refuse Téléchargements et la mémoire entière.

Vous pouvez changer d'avis au même endroit. Un appui long sur un dossier choisi le retire de la liste, sans rien supprimer.

### Les gestes

- **Ouvrir** : touchez un fichier. Les photos et les textes s'affichent dans l'appli, les autres fichiers dans l'appli adaptée.
- **Sélectionner** : appui long sur un fichier, puis touchez les autres.
- **Copier ou déplacer** : sélectionnez, touchez **Copier** ou **Déplacer**, ouvrez le dossier de destination, puis **Coller ici**. Cela marche aussi d'un cloud à l'autre.
- **Ajouter** : le bouton **+** crée un dossier ou envoie des fichiers du téléphone.

Un déplacement ne supprime l'original qu'une fois la copie terminée et vérifiée. Un transfert commencé continue quand l'appli est fermée ou verrouillée.

<a name="essais"></a>

## Premiers essais

Utilisez d'abord des fichiers sans importance.

- [ ] L'appli demande la biométrie ou le code à l'ouverture.
- [ ] Accès au téléphone : essayer un dossier choisi, puis tout le téléphone.
- [ ] Google Drive : connexion, puis ouverture d'une photo et d'un document Google.
- [ ] kDrive : connexion ; le bon kDrive est trouvé, ou l'adresse collée est acceptée.
- [ ] Filen : connexion avec le code de double authentification.
- [ ] Pour chacun : copier un petit fichier, le retrouver sur le site web, puis le supprimer.
- [ ] Dossier chiffré : le créer, y copier un fichier, et vérifier sur le site web que son nom est illisible.
- [ ] Copier un fichier du téléphone vers le dossier chiffré, puis de là vers un autre cloud.
- [ ] « Verrouiller maintenant » : les fichiers ne sont plus accessibles dans l'appli Fichiers.
- [ ] Mode avion : le message d'erreur est clair.

<a name="pc"></a>

## Lire le dossier chiffré sur un PC

Le dossier chiffré utilise le type `crypt` de [rclone](https://rclone.org) avec ses options par défaut.

1. Installez rclone et lancez `rclone config`.
2. Ajoutez votre Google Drive ou votre kDrive, par exemple sous le nom `GoogleDrive`.
3. Ajoutez un accès de type `crypt` :
   - `remote` : `GoogleDrive:Coffre` ;
   - chiffrement des noms de fichiers et de dossiers : valeurs par défaut ;
   - `password` : le mot de passe 1 ; `password2` : le mot de passe 2. Choisissez « Yes, type in my own password » pour les deux.
4. Vérifiez avec `rclone ls`, suivi du nom de l'accès et de deux-points.

Faites cet essai dès le début : il prouve que vos mots de passe sont bien sauvegardés.
