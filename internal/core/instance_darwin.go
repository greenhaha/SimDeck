package core

/*
#include <libproc.h>
#include <sys/sysctl.h>
#include <unistd.h>
#include <string.h>

// Restrict inspection to our own simulator launchers. Do not read or log
// unrelated processes' arguments. Return only the launcher's plist path.
static unsigned long long instanceStart(int pid) {
    struct proc_bsdinfo b = {0};
    if(proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &b, sizeof(b)) != sizeof(b)
        || b.pbi_uid != getuid() || strcmp(b.pbi_comm,"launchd_sim")) return 0;
    return (unsigned long long)b.pbi_start_tvsec*1000000 + b.pbi_start_tvusec;
}
static int launchers(int *ids, int max) {
    int n=proc_listpids(PROC_UID_ONLY, getuid(), ids, max*sizeof(int))/sizeof(int);
    int count=0;
    for(int i=0;i<n && i<max;i++){
        char name[64]={0};
        if(ids[i]>0 && proc_name(ids[i],name,sizeof(name))>0 && !strcmp(name,"launchd_sim"))
            ids[count++]=ids[i];
    }
    return count;
}
static unsigned long long launcherPath(int pid, char *out, int cap) {
    unsigned long long start=instanceStart(pid);
    if (!start) return 0;
    int mib[3]={CTL_KERN,KERN_PROCARGS2,pid};
    char args[65536];
    size_t len=sizeof(args);
    if(sysctl(mib,3,args,&len,NULL,0)!=0 || len<=sizeof(int))return 0;
    int argc;
    memcpy(&argc,args,sizeof(argc));
    if(argc<2)return 0;
    char *p=args+sizeof(int), *end=args+len;
    while(p<end && *p)p++; // executable
    while(p<end && !*p)p++;
    while(p<end && *p)p++; // argv[0]
    if(p>=end)return 0;
    p++;
    char *q=memchr(p,0,end-p);
    if(!q || q-p>=cap || start!=instanceStart(pid))return 0;
    memcpy(out,p,q-p+1);
    return start;
}
*/
import "C"

import "path/filepath"

func (i instance) alive() bool {
	return i.pid > 0 && i.start != 0 && uint64(C.instanceStart(C.int(i.pid))) == i.start
}

func identifyIOS(ds []device) {
	wanted := map[string]int{}
	for j, d := range ds {
		if d.State == "on" && filepath.IsAbs(d.dataPath) {
			wanted[filepath.Join(d.dataPath, "var/run/launchd_bootstrap.plist")] = j
		}
	}
	if len(wanted) == 0 {
		return
	}
	var ids [8192]C.int
	n := int(C.launchers(&ids[0], C.int(len(ids))))
	var path [4096]C.char
	for _, pid := range ids[:n] {
		stamp := C.launcherPath(pid, &path[0], C.int(len(path)))
		if stamp == 0 {
			continue
		}
		if j, ok := wanted[C.GoString(&path[0])]; ok {
			if ds[j].boot.pid != 0 {
				ds[j].boot = instance{pid: -1}
				continue
			}
			ds[j].boot = instance{int(pid), uint64(stamp)}
		}
	}
}
