# MesDrives sur Windows

La même appli pour votre PC : les fichiers du PC, de vos clouds, de vos dossiers chiffrés et le dossier commun au même endroit.

Il n'y a pas de fichier à télécharger tout prêt : vous créez `MesDrives.exe` vous-même, sur votre PC, en un double-clic. Il faut Windows 10 ou 11, une connexion à Internet et environ 5 Go de libre pendant la création.

- [Créer l'appli](#creer)
- [Reprendre les connexions du téléphone](#importer)
- [Utiliser l'appli](#utiliser)
- [Mettre à jour](#jour)
- [Sécurité](#securite)
- [En cas de problème](#problemes)
- [Premiers essais](#essais)

<a name="creer"></a>

## Créer l'appli

### 1. Installer Go (une seule fois)

Go est l'outil gratuit de Google qui fabrique l'appli.

1. Ouvrez <https://go.dev/dl/>.
2. Dans « Featured downloads », cliquez sur **Microsoft Windows**.
3. Ouvrez le fichier téléchargé et cliquez sur **Next** jusqu'à la fin, sans rien changer.

### 2. Télécharger le projet

1. Téléchargez <https://github.com/oregonox/SharedCloud/archive/refs/heads/main.zip>.
2. Dans l'Explorateur, faites un **clic droit** sur ce fichier, puis **Extraire tout**, puis **Extraire**.

### 3. Créer MesDrives.exe

1. Ouvrez le dossier extrait, puis le dossier `windows`.
2. Double-cliquez sur `build.bat` (ou `build` si Windows cache la fin des noms).
3. Si Windows affiche « Windows a protégé votre ordinateur », cliquez sur **Informations complémentaires**, puis sur **Exécuter quand même**.
4. Une fenêtre noire s'ouvre. La première fois, elle peut rester plusieurs minutes sans rien afficher : ne la fermez pas.
5. Quand elle affiche « C'est pret », le dossier s'ouvre avec `MesDrives.exe` sélectionné.

Déplacez `MesDrives.exe` où vous voulez, par exemple dans Documents. Pour le garder sous la main : clic droit, **Épingler à l'écran de démarrage** ou à la barre des tâches. Le reste du dossier peut être supprimé.

La création laisse environ 2 Go de composants sur le PC, pour que la fois suivante soit rapide. Pour récupérer cette place, ouvrez **Invite de commandes** depuis le menu Démarrer et tapez :

```bat
go clean -cache -modcache
```

<a name="importer"></a>

## Reprendre les connexions du téléphone

C'est le plus rapide : clouds, dossiers chiffrés et dossier commun arrivent d'un coup, sans retaper les mots de passe.

1. **Sur le téléphone**, ouvrez MesDrives, puis **Paramètres** → **Ce téléphone** → **Exporter la configuration**.
2. Choisissez un mot de passe solide. **Ne le laissez pas vide** : ce fichier donne accès à tous vos clouds.
3. Copiez le fichier sur le PC, de préférence avec un câble USB. Ne l'envoyez pas par e-mail.
4. **Sur le PC**, ouvrez MesDrives, cliquez sur **Importer du téléphone**, choisissez le fichier et tapez le mot de passe.
5. Supprimez le fichier du téléphone et du PC, puis videz la Corbeille.

Vous pouvez aussi connecter chaque cloud à la main dans **Paramètres**. Pour revoir un dossier chiffré, il faut alors ses deux mots de passe.

Si un cloud demande plus tard de se reconnecter sur l'un des appareils, faites-le sur cet appareil : **Paramètres**, cliquez sur ce cloud dans **Mes clouds**, puis **Se reconnecter**.

<a name="utiliser"></a>

## Utiliser l'appli

La colonne de gauche montre vos photos, vos dossiers chiffrés (dont le dossier commun), vos clouds et les dossiers du PC. **Tout** réunit l'ensemble.

- **Ouvrir** : double-clic. Un fichier du cloud s'ouvre dans votre logiciel habituel, et vos changements sont renvoyés dans le cloud quelques secondes après chaque enregistrement. Un document Google s'ouvre en copie, sans renvoi.
- **Aperçu** d'une photo, d'une vidéo ou d'un texte : barre d'espace. Dans **Photos**, un double-clic suffit. Si une vidéo ne se lit pas, **Ouvrir avec…** utilise votre lecteur habituel.
- **Modifier une photo** : ouvrez-la, puis **Modifier** pour la recadrer ou la tourner. Une copie est créée à côté ; l'original ne change pas.
- **Vérifier mes clés** : dans les **Paramètres**, pour savoir si les deux mots de passe que vous avez notés sont les bons.
- **Copier ou déplacer** : faites glisser vers un dossier ou un nom de la colonne de gauche. Dans le même cloud ou le même disque, cela déplace ; ailleurs, cela copie. **Ctrl** force la copie, **Maj** force le déplacement. L'appli affiche ce qu'elle va faire. Ctrl+C, Ctrl+X et Ctrl+V marchent aussi.
- **Ajouter** : faites glisser des fichiers depuis l'Explorateur, ou **Ajouter des fichiers**.
- **Photos** : dans la colonne de gauche, **Photos** s'ouvre sur **Mes photos** : celles de tous vos clouds et des dossiers choisis pour la sauvegarde, ou du dossier **Images** si vous n'en avez pas choisi. **Autres dossiers** montre les autres dossiers du PC qui contiennent des photos, et les captures d'écran. Le bouton **Choisir les dossiers**, en bas de cette page (ou dans **Paramètres** → **Photos**), permet de cocher les dossiers du PC, les clouds et les dossiers chiffrés à afficher dans **Mes photos**. **Ajouter un dossier du PC** sert par exemple pour un dossier sur un autre disque. Décocher ne supprime rien. Un petit nuage jaune barré signale une photo qui n'est encore dans aucun cloud. Les boutons du haut les regroupent par année, mois ou jour ; la molette avec la touche **Ctrl** fait la même chose. Les **souvenirs**, en haut, montrent ce que vous avez photographié le même jour les années passées. **Filtrer** montre par exemple celles qui ne sont pas sauvegardées dans un cloud, ou les classe par dossier. Cliquez sur une date dans la colonne de droite pour y aller. En supprimant une photo ici, vous choisissez si ses copies sont supprimées aussi. Pour voir un seul dossier en grandes vignettes, utilisez le bouton **Affichage photo**, en haut à droite. Les **albums** regroupent des photos sans les déplacer. Avec un dossier commun, ce sont les mêmes que sur le téléphone.
- **Gros fichiers et doublons** : dans les **Paramètres**, trouve ce qui prend le plus de place sur le PC et dans vos clouds. Vérifiez toujours le choix avant de supprimer.
- **Favoris** : clic droit sur un fichier ou un dossier, puis **Ajouter aux favoris**. Ils sont réunis dans **Favoris**, en haut de la colonne de gauche. Avec un dossier commun, ceux de vos clouds sont les mêmes que sur le téléphone.
- **Partager par un lien** : clic droit sur un fichier ou un dossier de Google Drive ou de kDrive, puis **Partager par un lien…**. Toute personne qui a le lien peut voir et télécharger le fichier. Pour arrêter : **Paramètres** → **Fichiers et recherche** → **Liens de partage**. Le [guide](GUIDE.md#liens) donne les détails.
- **Hors connexion** : clic droit sur un fichier ou un dossier d'un cloud, puis **Garder hors connexion**. Sans Internet, il s'ouvre en lecture seule. Les copies sont chiffrées sur le PC.
- **Sauvegarde des photos** : dans les **Paramètres**, choisissez les dossiers du PC à copier et le cloud ou le dossier chiffré qui les reçoit. La copie se fait quand MesDrives est ouvert, et ne supprime jamais rien.
- **Importer Google Photos** : dans les **Paramètres**, rubrique **Photos**. Les étapes sont écrites dans la fenêtre et détaillées dans le [guide](GUIDE.md#importer-google-photos). Le PC est le meilleur endroit pour le faire quand il y a beaucoup de photos. Laissez MesDrives ouvert et empêchez la mise en veille ; si vous fermez, l'importation reprend à la prochaine ouverture.
- **Miniatures** : les petites images des photos de vos clouds sont gardées sur le PC, chiffrées, pour s'afficher tout de suite. Les **Paramètres** permettent de changer la place qu'elles prennent ou de les effacer.
- **Tout le reste** : clic droit.
- **Rechercher** : en haut à droite, ou Ctrl+F. **Partout** cherche dans vos clouds et dans les dossiers habituels du PC. Pour chercher dans un disque entier, ouvrez-le d'abord. Pour chercher aussi dans le texte des documents, choisissez les dossiers à lire dans **Paramètres** → **Chercher dans le contenu**.
- **Trier** : cliquez sur le nom d'une colonne, ou sur le bouton de tri.

Un fichier du PC supprimé va dans la Corbeille de Windows. Une clé USB et un disque réseau n'en ont pas : la suppression y est définitive.

### Les dossiers communs

Vous pouvez en avoir plusieurs et choisir leurs clouds, comme sur le téléphone : le [guide](GUIDE.md#commun) explique comment les créer, les changer et les supprimer.

- Ils se mettent à jour quand MesDrives est ouverte sur le PC.
- Choisissez **le même original** sur le téléphone et sur le PC. Avec l'import, c'est automatique.
- Si vous changez d'original sur le téléphone, exportez et importez de nouveau la configuration.
- Évitez de modifier le même fichier sur les deux appareils au même moment.

<a name="jour"></a>

## Mettre à jour

Téléchargez de nouveau le projet, relancez `build.bat`, fermez MesDrives et remplacez l'ancien `MesDrives.exe`. Vos connexions sont conservées.

<a name="securite"></a>

## Sécurité

- Vos accès sont enregistrés chiffrés dans `%LOCALAPPDATA%\MesDrives`. La clé est protégée par votre compte Windows : copiés sur un autre PC ou lus depuis un autre compte, ces fichiers sont inutilisables.
- **Cette version n'a pas de verrouillage.** Quelqu'un qui utilise votre session Windows ouverte peut ouvrir MesDrives. Verrouillez le PC quand vous le quittez : touche Windows + L.
- Un virus actif dans votre session pourrait lire vos fichiers, comme pour tout logiciel de cloud.
- Un fichier du cloud ouvert dans un logiciel est copié **déchiffré** sur le PC. MesDrives efface cette copie en se fermant, ou au lancement suivant si le fichier était encore ouvert.
- Un antivirus ou le réseau d'une entreprise peut examiner les connexions s'il a installé son certificat dans Windows. L'appli Android bloque ces certificats, celle-ci non.
- Ni pub, ni télémétrie, ni serveur intermédiaire.

Pour tout retirer d'un PC : supprimez `MesDrives.exe`, puis tapez `%LOCALAPPDATA%` dans la barre d'adresse de l'Explorateur et supprimez le dossier `MesDrives`. Vos fichiers restent dans vos clouds.

<a name="problemes"></a>

## En cas de problème

| Message | Que faire |
| --- | --- |
| « Go n'est pas installe » | Refaites l'étape 1, puis relancez `build.bat`. |
| « Il manque des fichiers » | Le ZIP n'a pas été extrait : clic droit, **Extraire tout**. |
| « La creation a echoue » | Vérifiez Internet et relancez. Sinon, copiez le texte de la fenêtre noire et envoyez-le-moi. |
| WebView2 à installer | Acceptez : c'est le composant de Microsoft qui dessine la fenêtre. Il est déjà présent sur Windows 11. |
| « Contrôle intelligent des applications » bloque l'appli | Cette protection de Windows 11 refuse les applis sans signature payante. La couper est votre choix : sur certaines versions de Windows, on ne peut pas la réactiver ensuite. |
| « Vos connexions ne peuvent pas être lues » | Cela arrive après une réinstallation de Windows. Choisissez **Repartir de zéro**, puis importez de nouveau. |

<a name="essais"></a>

## Premiers essais

L'appli a été testée avec de faux clouds, mais pas encore sur un vrai PC Windows. Utilisez d'abord des fichiers sans importance.

- [ ] L'appli s'ouvre et montre les dossiers du PC.
- [ ] Import depuis le téléphone : tous les clouds apparaissent et s'ouvrent.
- [ ] Copier un petit fichier vers chaque cloud, le retrouver sur le téléphone.
- [ ] Faire glisser un fichier depuis l'Explorateur.
- [ ] Ouvrir un document du cloud, le modifier, l'enregistrer : « est enregistré dans le cloud » s'affiche.
- [ ] Supprimer un fichier du PC : il est dans la Corbeille de Windows.
- [ ] Gros fichiers et doublons : lancer la recherche avec vos vrais clouds.
- [ ] Dossier commun : ajouter un fichier, attendre « À jour ».
- [ ] Fermer puis rouvrir l'appli : les connexions sont toujours là.

## Pour les curieux

Le code est dans [`windows/`](../windows). Il ne contient que ce qui est propre à Windows. Tout le reste est commun avec l'appli Android : l'affichage et les règles sont dans [`rcbridge/core/`](../rcbridge/core), au-dessus de [rclone](https://rclone.org). La fenêtre utilise [Wails](https://wails.io) (licence MIT). Les fichiers `rsrc_windows_*.syso` contiennent l'icône : ils sont créés avec `go-winres make` à partir de `windows/winres/`.
