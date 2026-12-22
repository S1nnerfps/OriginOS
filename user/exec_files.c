#include "abi.h"

static void require(int ok,int line) {
 if(!ok) {char msg[]="FILES FAIL 000\n";msg[11]='0'+(line/100)%10;msg[12]='0'+(line/10)%10;msg[13]='0'+line%10;os_write(2,msg,sizeof(msg)-1);os_exit(line);}
}
#define CHECK(x) require((x),__LINE__)
static int equal(const char*a,const char*b,unsigned n) {for(unsigned i=0;i<n;i++)if(a[i]!=b[i])return 0;return 1;}
void _start(long argc,char **argv) {
 char buffer[64];struct os_stat original,replacement;struct os_dirent entry;
 if(argc==2&&equal(argv[1],"tty",4)) {
  CHECK(os_write(1,"TTY waiting\n",12)==12);
  CHECK(os_read(0,(void*)0x80000000,1)==-1);
  CHECK(os_read(0,buffer,1)==1&&buffer[0]=='Z');
  CHECK(os_write(1,"TTY user checks passed\n",23)==23);os_exit(0);
 }
 long persist=os_open("/persistent",O_RDONLY);
 const char marker[]="OriginOS persistent state\n";
 if(persist>=0) {
  CHECK(os_read(persist,buffer,sizeof(marker)-1)==sizeof(marker)-1);
  CHECK(equal(buffer,marker,sizeof(marker)-1));CHECK(os_close(persist)==0);
  CHECK(os_write(1,"FILES persisted\n",16)==16);
 } else {
  persist=os_open("/persistent",O_CREAT|O_WRONLY);CHECK(persist>=0);
  CHECK(os_write(persist,marker,sizeof(marker)-1)==sizeof(marker)-1);CHECK(os_close(persist)==0);
  CHECK(os_write(1,"FILES created\n",14)==14);
 }
 os_mkdir("/work");os_unlink("/work/temp");
 long fd=os_open("/work/temp",O_CREAT|O_RDWR);CHECK(fd>=0);
 CHECK(os_write(fd,"abcdef",6)==6);CHECK(os_fstat(fd,&original)==0&&original.size==6);
 CHECK(os_write(fd,(void*)0x80000000,1)==-1);CHECK(os_seek(fd,0)==0);
 long duplicate=os_dup(fd);CHECK(duplicate>=0);
 CHECK(os_read(duplicate,buffer,1)==1&&buffer[0]=='a');
 CHECK(os_read(fd,(void*)0x80000000,1)==-1);
 long child=os_fork();CHECK(child>=0);
 if(child==0) {CHECK(os_read(fd,buffer,1)==1&&buffer[0]=='b');os_exit(42);}
 int status;CHECK(os_wait(&status)==child&&status==42);
 CHECK(os_read(fd,buffer,1)==1&&buffer[0]=='c');
 long other=os_open("/work/temp",O_RDONLY);CHECK(other>=0);
 CHECK(os_read(other,buffer,1)==1&&buffer[0]=='a');
 CHECK(os_unlink("/work/temp")==0);CHECK(os_open("/work/temp",O_RDONLY)==-1);
 CHECK(os_fstat(fd,&original)==0&&original.links==0);
 long fresh=os_open("/work/temp",O_CREAT|O_RDWR);CHECK(fresh>=0);
 CHECK(os_fstat(fresh,&replacement)==0&&replacement.inode!=original.inode);
 CHECK(os_write(fresh,"new",3)==3);CHECK(os_unlink("/work/temp")==0);
 CHECK(os_seek(fresh,0)==0);CHECK(os_read(fresh,buffer,64)==3&&equal(buffer,"new",3));CHECK(os_read(fresh,buffer,64)==0);
 CHECK(os_read(fd,buffer,3)==3&&equal(buffer,"def",3));CHECK(os_read(fd,buffer,1)==0);
 CHECK(os_close(fd)==0&&os_close(duplicate)==0&&os_close(other)==0&&os_close(fresh)==0);
 long dir=os_open("/work",O_RDONLY);CHECK(dir>=0);
 CHECK(os_readdir(dir,(void*)0x80000000)==-1);CHECK(os_readdir(dir,&entry)==1&&equal(entry.name,".\0",2));
 CHECK(os_readdir(dir,&entry)==1&&equal(entry.name,"..\0",3));CHECK(os_readdir(dir,&entry)==0);
 CHECK(os_close(dir)==0);CHECK(os_mkdir("/work/child")==0);CHECK(os_unlink("/work")==-1);CHECK(os_unlink("/work/child")==0);
 fd=os_open("/work/temp",O_CREAT|O_RDWR);CHECK(fd>=0);CHECK(os_write(fd,"truncate",8)==8);
 other=os_open("/work/temp",O_WRONLY|O_TRUNC);CHECK(other>=0);CHECK(os_fstat(fd,&original)==0&&original.size==0);
 CHECK(os_close(other)==0);CHECK(os_dup2(fd,7)==7);CHECK(os_close(fd)==0);CHECK(os_close(7)==0);CHECK(os_unlink("/work/temp")==0);
 CHECK(os_write(1,"FILES user checks passed\n",25)==25);os_exit(0);
}
